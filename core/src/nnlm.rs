// Modified by FreeType; compare with WowType 5e9eb28f for the original implementation.
//! 字级神经语言模型：给整句候选重排。读两种文件，结构完全一样：
//!
//! - WowType 自己训的 `nnlm.bin`（WTNN 格式，随安装包分发，训练和导出见 `tools/nnlm/train.py`）；
//! - 微信输入法自带的 `nlrgpt2_nnlm.bin`：腾讯的，**不随 WowType 分发**，用户在设置里从微信输入法的
//!   安装包导入。文件格式和模型结构见 `docs/DATA.md` 的 NNLM 一节，简单说：
//!
//! - 文件 = 1 字节标志 + u32 长度 + TFLite 模型 + 字表哈希表 + 末尾一段 JSON；
//! - 模型是 3 层 GPT-2（d=256，4 头，词表 5594 个字，最长 512 位置），权重全是 float32；
//! - 字表的值里直接带了字的码位和编号，所以不用重算哈希就能还原出「字 -> 编号」。
//!
//! WowType 自己的模型 WTNN 版本 1 和微信的一样大；版本 2 的文件头里写着层数、宽度这些尺寸（[`Dims`]），
//! 可以训得更大。
//!
//! 推理是纯 Rust 的逐字前向（带 KV 缓存），3 层、宽 256 时一步约 4M 次乘加。同一个前缀算过就缓存起来，
//! 用户接着打字时，前面的字不用再算。x86 上有 AVX 和 F16C 时，WTNN 的大矩阵按半精度原样存、
//! 用手写的 AVX 内核算（[`dots_f16_avx`]），和通用的写法一位不差。

use std::collections::HashMap;
use std::path::Path;
use std::sync::Mutex;

use anyhow::{bail, Context, Result};

// 微信的模型和 WTNN 版本 1 的尺寸（[`Dims::V1`]）
const D: usize = 256;
const HEADS: usize = 4;
const FF: usize = 1024;
const MAX_POS: usize = 512;
const LAYERS: usize = 3;

/// 模型的尺寸：宽、头数、前馈层的宽、层数、最多几个位置。
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Dims {
    pub d: usize,
    pub heads: usize,
    pub ff: usize,
    pub layers: usize,
    pub max_pos: usize,
}

impl Dims {
    /// 微信输入法的模型、WTNN 版本 1。
    pub const V1: Dims = Dims {
        d: D,
        heads: HEADS,
        ff: FF,
        layers: LAYERS,
        max_pos: MAX_POS,
    };

    fn head_dim(&self) -> usize {
        self.d / self.heads
    }

    /// 文件头里的尺寸说得通（不会让后面按尺寸切权重时越界、除零，也不会大到要几 GB 内存）。
    fn check(&self) -> Result<()> {
        let ok = (32..=2048).contains(&self.d)
            && (1..=32).contains(&self.heads)
            && self.d % self.heads == 0
            && self.head_dim() % 8 == 0
            && (self.d..=8 * self.d).contains(&self.ff)
            && (1..=24).contains(&self.layers)
            && (64..=4096).contains(&self.max_pos);
        if !ok {
            bail!("WTNN 尺寸不对：{self:?}");
        }
        Ok(())
    }
}

/// 特殊编号（模型训练时的约定）。
pub const UNK: u32 = 1;
pub const BOS: u32 = 2;

/// 上下文最多取光标前多少个字。
const MAX_CONTEXT: usize = 24;
/// 前缀缓存最多占多少字节（不算哈希表本身）：3 层、宽 256 的模型一个状态约 7 KB，存 6000 个。
/// 大一点的模型状态也大，按这个预算少存几个（[`Nnlm::cache_cap`]）。
const CACHE_BYTES: usize = 6000 * 7 * 1024;

/// 一个权重矩阵，按 [输出, 输入] 一行一行存。
enum Mat {
    F32(Vec<f32>),
    /// WTNN 的权重本来就是半精度：原样存着，用的时候再转成单精度（[`dots_f16_avx`] 在寄存器里转）。
    /// 半精度转单精度是精确的，转完以后的乘加和 F32 一模一样，算出来一位不差。好处是占的内存少一半
    /// （宽 384、4 层的模型 40 MB → 20 MB；Windows 上每个应用进程各载一份），一次只算一两个字时要从内存里
    /// 读的也少一半。只在转得快的机器上这样存（[`fast_widen`]），别的载入时就转好。
    F16(Vec<u16>),
}

impl Mat {
    /// 第 i 个数。
    #[inline(always)]
    fn get(&self, i: usize) -> f32 {
        match self {
            Mat::F32(w) => w[i],
            Mat::F16(w) => f16_to_f32(w[i]),
        }
    }

    #[allow(dead_code)]
    fn all_finite(&self) -> bool {
        match self {
            Mat::F32(w) => w.iter().all(|v| v.is_finite()),
            // 指数全是 1 的是无穷和 NaN
            Mat::F16(w) => w.iter().all(|h| h & 0x7c00 != 0x7c00),
        }
    }

    /// 每行 n 个数，按 [`ROWS`] 行一组、单精度交给 `f(第几行起, 这几行)`；最后凑不满一组的一行一行给。
    #[inline(always)]
    fn blocks(&self, n: usize, mut f: impl FnMut(usize, &[f32])) {
        let mut r = 0;
        match self {
            Mat::F32(w) => {
                let mut blocks = w.chunks_exact(n * ROWS);
                for block in blocks.by_ref() {
                    f(r, block);
                    r += ROWS;
                }
                for row in blocks.remainder().chunks_exact(n) {
                    f(r, row);
                    r += 1;
                }
            }
            Mat::F16(w) => {
                let mut buf = vec![0.0f32; n * ROWS];
                let mut blocks = w.chunks_exact(n * ROWS);
                for block in blocks.by_ref() {
                    widen(block, &mut buf);
                    f(r, &buf);
                    r += ROWS;
                }
                for row in blocks.remainder().chunks_exact(n) {
                    widen(row, &mut buf[..n]);
                    f(r, &buf[..n]);
                    r += 1;
                }
            }
        }
    }
}

struct Layer {
    ln1_g: Vec<f32>,
    ln1_b: Vec<f32>,
    attn_w: Mat, // [3D, D]
    attn_b: Vec<f32>,
    proj_w: Mat, // [D, D]
    proj_b: Vec<f32>,
    ln2_g: Vec<f32>,
    ln2_b: Vec<f32>,
    fc_w: Mat, // [FF, D]
    fc_b: Vec<f32>,
    out_w: Mat, // [D, FF]
    out_b: Vec<f32>,
}

/// 一个前缀算完后留下的东西：最后一个字在各层的 k、v，以及最后一层的输出和 log-sum-exp。
/// 下一个字的 log 概率 = wte[字]·y - lse。
struct State {
    kv: Vec<f32>, // [层][2][宽]
    y: Vec<f32>,  // [D]
    lse: f32,
    used: u64,
}

pub struct Nnlm {
    dims: Dims,
    vocab: HashMap<char, u32>,
    wte: Mat,      // [V, 宽]
    wpe: Vec<f32>, // [最多几个位置, 宽]
    layers: Vec<Layer>,
    lnf_g: Vec<f32>,
    lnf_b: Vec<f32>,
    vocab_size: usize,
    /// WTNN 文件头里的说明（第一行是 `wowtype-data:` 版本标记，后面是 JSON：名字、版本、语料、许可证）；
    /// 微信的模型没有。
    meta: Option<String>,
    cache: Mutex<Cache>,
    /// 前缀缓存最多存几个状态（[`CACHE_BYTES`] 除以一个状态的大小）。
    cache_cap: usize,
}

#[derive(Default)]
struct Cache {
    states: HashMap<Vec<u32>, State>,
    clock: u64,
}

impl Nnlm {
    pub fn load<P: AsRef<Path>>(path: P) -> Result<Self> {
        let path = path.as_ref();
        let data = std::fs::read(path).with_context(|| format!("读取 {}", path.display()))?;
        Self::from_bytes(&data).with_context(|| format!("解析 {}", path.display()))
    }

    pub fn from_bytes(data: &[u8]) -> Result<Self> {
        if data.starts_with(WTNN_MAGIC) {
            return Self::from_wtnn(data);
        }
        if data.len() < 16 || data[0] != 1 {
            bail!("不是 nlrgpt2_nnlm.bin（文件头不对）");
        }
        let tfl_len = u32_at(data, 1)? as usize;
        let tfl = data.get(5..5 + tfl_len).context("TFLite 段越界")?;
        let mut tensors = read_tflite_tensors(tfl)?;
        let vocab = read_vocab(data, 5 + tfl_len)?;

        const P: &str = "tfgpt2lm_head_custom_model/transformer/";
        // 词表大小从 wte 的长度推出来
        let wte_key = tensors
            .keys()
            .find(|k| k.contains(&format!("{P}wte/Gather/resource")))
            .cloned()
            .context("找不到 wte")?;
        let wte = tensors.remove(&wte_key).unwrap().1;
        if wte.len() % D != 0 {
            bail!("wte 长度 {} 不是 {D} 的倍数", wte.len());
        }
        let vocab_size = wte.len() / D;
        if vocab_size < 1000 || vocab.values().any(|&id| id as usize >= vocab_size) {
            bail!("字表和模型对不上（词表 {vocab_size}）");
        }
        let mut take = |pattern: &[&str], shape: &[usize]| -> Result<Vec<f32>> {
            let hits: Vec<String> = tensors
                .keys()
                .filter(|k| pattern.iter().all(|p| k.contains(p)))
                .cloned()
                .collect();
            if hits.len() != 1 {
                bail!("找不到唯一的权重 {pattern:?}（命中 {}）", hits.len());
            }
            let (got_shape, values) = tensors.remove(&hits[0]).unwrap();
            if values.len() != shape.iter().product::<usize>() {
                bail!("权重 {pattern:?} 形状 {got_shape:?}，期望 {shape:?}");
            }
            Ok(values)
        };
        let wpe = take(&[&format!("{P}Gather/resource")], &[MAX_POS, D])?;
        let mut layers = Vec::with_capacity(LAYERS);
        for l in 0..LAYERS {
            let h = format!("h_._{l}/");
            let h = h.as_str();
            layers.push(Layer {
                ln1_g: take(&[h, "ln_1/batchnorm/mul/"], &[D])?,
                ln1_b: take(&[h, "ln_1/batchnorm/ReadVariableOp/"], &[D])?,
                attn_w: Mat::F32(take(&[h, "attn/c_attn/MatMul"], &[3 * D, D])?),
                attn_b: take(&[h, "attn/c_attn/add/"], &[3 * D])?,
                proj_w: Mat::F32(take(&[h, "attn/c_proj/MatMul"], &[D, D])?),
                proj_b: take(&[h, "attn/c_proj/add/"], &[D])?,
                ln2_g: take(&[h, "ln_2/batchnorm/mul/"], &[D])?,
                ln2_b: take(&[h, "ln_2/batchnorm/ReadVariableOp/"], &[D])?,
                fc_w: Mat::F32(take(&[h, "mlp/c_fc/MatMul"], &[FF, D])?),
                fc_b: take(&[h, "mlp/c_fc/add/"], &[FF])?,
                out_w: Mat::F32(take(&[h, "mlp/c_proj/MatMul"], &[D, FF])?),
                out_b: take(&[h, "mlp/c_proj/add/"], &[D])?,
            });
        }
        let lnf_g = take(&[&format!("{P}ln_f/batchnorm/mul/")], &[D])?;
        let lnf_b = take(&[&format!("{P}ln_f/batchnorm/ReadVariableOp/")], &[D])?;
        Ok(Self {
            dims: Dims::V1,
            vocab,
            wte: Mat::F32(wte),
            wpe,
            layers,
            lnf_g,
            lnf_b,
            vocab_size,
            meta: None,
            cache: Mutex::new(Cache::default()),
            cache_cap: cache_cap(Dims::V1),
        })
    }

    /// WowType 自己的格式（`tools/nnlm/train.py` 导出）：
    /// `WTNN`、u32 版本、u32 说明长度 + 说明（第一行是 `wowtype-data:` 版本标记，后面是 JSON）、
    /// （版本 2 才有）u32 宽、头数、前馈层的宽、层数、最多几个位置（[`Dims`]，版本 1 是 [`Dims::V1`]）、
    /// u32 词表大小 V、u32 字数 N、N 组 (u32 码位, u32 编号)、
    /// float16 权重（wte、wpe、每层 12 个、ln_f 两个，顺序和形状同推理代码）。
    fn from_wtnn(data: &[u8]) -> Result<Self> {
        let version = u32_at(data, 4)?;
        if version != 1 && version != 2 {
            bail!("WTNN 版本 {version} 不认识");
        }
        let meta_len = u32_at(data, 8)? as usize;
        let meta = data.get(12..12 + meta_len).context("WTNN 说明越界")?;
        let meta = std::str::from_utf8(meta).ok().map(str::to_owned);
        let mut at = 12 + meta_len;
        let dims = if version == 2 {
            let field = |i: usize| u32_at(data, at + 4 * i).map(|v| v as usize);
            let dims = Dims {
                d: field(0)?,
                heads: field(1)?,
                ff: field(2)?,
                layers: field(3)?,
                max_pos: field(4)?,
            };
            at += 20;
            dims
        } else {
            Dims::V1
        };
        dims.check()?;
        let Dims {
            d,
            ff,
            layers: n_layers,
            max_pos,
            ..
        } = dims;
        let vocab_size = u32_at(data, at)? as usize;
        let n = u32_at(data, at + 4)? as usize;
        if !(1000..65536).contains(&vocab_size) || n > vocab_size {
            bail!("WTNN 词表大小不对（{vocab_size}，{n} 个字）");
        }
        at += 8;
        let mut vocab = HashMap::with_capacity(n);
        for _ in 0..n {
            let cp = u32_at(data, at)?;
            let id = u32_at(data, at + 4)?;
            at += 8;
            if id as usize >= vocab_size {
                bail!("WTNN 字表编号越界");
            }
            if let Some(ch) = char::from_u32(cp) {
                vocab.insert(ch, id);
            }
        }
        // 大矩阵转得快的机器上按半精度原样存（Mat::F16），别的、还有偏置和 LayerNorm 这些小的转成单精度
        let half = fast_widen();
        let mut raw = |len: usize| -> Result<Vec<u16>> {
            let byte_len = len.checked_mul(2).context("WTNN 权重长度溢出")?;
            let end = at.checked_add(byte_len).context("WTNN 权重越界")?;
            let bytes = data.get(at..end).context("WTNN 权重不完整")?;
            at = end;
            let values: Vec<u16> = bytes
                .chunks_exact(2)
                .map(|b| u16::from_le_bytes([b[0], b[1]]))
                .collect();
            if values.iter().any(|&h| h & 0x7c00 == 0x7c00) {
                bail!("WTNN 权重里有非有限数");
            }
            Ok(values)
        };
        let widened = |bits: Vec<u16>| -> Vec<f32> { bits.into_iter().map(f16_to_f32).collect() };
        let mat = |bits: Vec<u16>| -> Mat {
            if half {
                Mat::F16(bits)
            } else {
                Mat::F32(widened(bits))
            }
        };
        let wte = mat(raw(vocab_size * d)?);
        let wpe = widened(raw(max_pos * d)?);
        let mut layers = Vec::with_capacity(n_layers);
        for _ in 0..n_layers {
            layers.push(Layer {
                ln1_g: widened(raw(d)?),
                ln1_b: widened(raw(d)?),
                attn_w: mat(raw(3 * d * d)?),
                attn_b: widened(raw(3 * d)?),
                proj_w: mat(raw(d * d)?),
                proj_b: widened(raw(d)?),
                ln2_g: widened(raw(d)?),
                ln2_b: widened(raw(d)?),
                fc_w: mat(raw(ff * d)?),
                fc_b: widened(raw(ff)?),
                out_w: mat(raw(d * ff)?),
                out_b: widened(raw(d)?),
            });
        }
        let lnf_g = widened(raw(d)?);
        let lnf_b = widened(raw(d)?);
        if at != data.len() {
            bail!("WTNN 文件末尾有多余数据");
        }
        Ok(Self {
            dims,
            vocab,
            wte,
            wpe,
            layers,
            lnf_g,
            lnf_b,
            vocab_size,
            meta,
            cache: Mutex::new(Cache::default()),
            cache_cap: cache_cap(dims),
        })
    }

    pub fn vocab_size(&self) -> usize {
        self.vocab_size
    }

    /// 模型的尺寸（层数、宽……）。
    pub fn dims(&self) -> Dims {
        self.dims
    }

    /// 模型自带的说明（WTNN 的版本标记和 JSON）；微信的模型是 None。
    pub fn meta(&self) -> Option<&str> {
        self.meta.as_deref()
    }

    /// 字 -> 编号；不认识的字给 `<unk>`。
    pub fn token(&self, ch: char) -> u32 {
        self.vocab.get(&ch).copied().unwrap_or(UNK)
    }

    pub fn knows(&self, ch: char) -> bool {
        self.vocab.contains_key(&ch)
    }

    /// 光标前的文本转成编号前缀：`<s>` + 最后至多 24 个字。遇到换行就从换行后开始。
    pub fn context_tokens(&self, context: &str) -> Vec<u32> {
        let tail = context.rsplit('\n').next().unwrap_or("").trim_start();
        let chars: Vec<char> = tail.chars().filter(|c| !c.is_whitespace()).collect();
        let start = chars.len().saturating_sub(MAX_CONTEXT);
        let mut out = Vec::with_capacity(chars.len() - start + 1);
        out.push(BOS);
        out.extend(chars[start..].iter().map(|&c| self.token(c)));
        out
    }

    /// log P(text | prefix)，逐字相加（自然对数）。prefix 必须以 `<s>` 开头。
    pub fn score(&self, prefix: &[u32], text: &str) -> f64 {
        let tokens: Vec<u32> = text
            .chars()
            .filter(|c| !c.is_whitespace())
            .map(|c| self.token(c))
            .collect();
        self.score_tokens(prefix, &tokens)
    }

    pub fn score_tokens(&self, prefix: &[u32], tokens: &[u32]) -> f64 {
        self.score_tokens_many(prefix, &[tokens])[0]
    }

    /// 同 [`Nnlm::score`]，一次给几句（束搜索的几条整句）。结果和一句一句地 `score` 一位不差。
    ///
    /// 几句要算的字一层一层（同样长的前缀）放在一起算：每一步的大头是把十几 MB 权重从内存里读一遍，
    /// 一起算时每行权重读一次给这一层的几句都用上（#227：接着打一个字，8 条整句要新算二三十步，
    /// 以前一步一步算要十几毫秒）。
    pub fn score_many(&self, prefix: &[u32], texts: &[&str]) -> Vec<f64> {
        let tokens: Vec<Vec<u32>> = texts
            .iter()
            .map(|text| {
                text.chars()
                    .filter(|c| !c.is_whitespace())
                    .map(|c| self.token(c))
                    .collect()
            })
            .collect();
        let refs: Vec<&[u32]> = tokens.iter().map(Vec::as_slice).collect();
        self.score_tokens_many(prefix, &refs)
    }

    /// 同 [`Nnlm::score_many`]，另外给每句「在这儿停下」的 log 概率：下一个是 `<s>`（训练语料里句子之间的分隔）
    /// 或者 [`Nnlm::end_tokens`] 里的标点。要多算每句最后一个字那一步。
    pub fn score_many_end(&self, prefix: &[u32], texts: &[&str]) -> Vec<(f64, f64)> {
        let tokens: Vec<Vec<u32>> = texts
            .iter()
            .map(|text| {
                text.chars()
                    .filter(|c| !c.is_whitespace())
                    .map(|c| self.token(c))
                    .collect()
            })
            .collect();
        let refs: Vec<&[u32]> = tokens.iter().map(Vec::as_slice).collect();
        let ends = self.end_tokens();
        self.score_tokens_many_with(prefix, &refs, Some(&ends))
    }

    /// 一段话可以在这儿停下：下一个是 `<s>` 或者句末、句中的标点（字表里有的）。
    pub fn end_tokens(&self) -> Vec<u32> {
        let mut out = vec![BOS];
        out.extend(
            "，。！？；：、…!?,.;:~～"
                .chars()
                .filter_map(|c| self.vocab.get(&c).copied()),
        );
        out
    }

    fn score_tokens_many(&self, prefix: &[u32], texts: &[&[u32]]) -> Vec<f64> {
        self.score_tokens_many_with(prefix, texts, None)
            .into_iter()
            .map(|(s, _)| s)
            .collect()
    }

    /// 逐字的 log 概率之和；`end` 给了时还算接在整句后面是 `end` 里某一个的 log 概率（没给是 0）。
    fn score_tokens_many_with(
        &self,
        prefix: &[u32],
        texts: &[&[u32]],
        end: Option<&[u32]>,
    ) -> Vec<(f64, f64)> {
        let mut out = vec![(0.0f64, 0.0f64); texts.len()];
        // 每句：(在 out 里的下标, 上下文 + 这句除最后一个字以外的字)；读的是这些前缀各自的状态
        let mut seqs: Vec<(usize, Vec<u32>)> = Vec::new();
        for (i, tokens) in texts.iter().enumerate() {
            if prefix.is_empty() || tokens.is_empty() {
                continue;
            }
            let mut seq: Vec<u32> = prefix.to_vec();
            // 太长就截掉开头的上下文（保留 <s>）
            let max_pos = self.dims.max_pos;
            let over = (seq.len() + tokens.len()).saturating_sub(max_pos);
            if over > 0 {
                let keep = seq.len().saturating_sub(over).max(1);
                let cut = seq.len() - keep;
                seq.drain(1..1 + cut.min(seq.len() - 1));
                if seq.len() + tokens.len() > max_pos {
                    continue;
                }
            }
            // 要算停下的概率时连最后一个字也算一步
            let upto = tokens.len() - usize::from(end.is_none());
            seq.extend_from_slice(&tokens[..upto]);
            seqs.push((i, seq));
        }
        if seqs.is_empty() {
            return out;
        }
        let Ok(mut cache) = self.cache.lock() else {
            return out;
        };
        cache.clock += 1;
        let all: Vec<&[u32]> = seqs.iter().map(|(_, s)| s.as_slice()).collect();
        self.ensure_many(&mut cache, &all);
        for (i, seq) in &seqs {
            let tokens = texts[*i];
            let base = seq.len() + usize::from(end.is_none()) - tokens.len();
            let mut total = 0.0f64;
            for (j, &tok) in tokens.iter().enumerate() {
                let state = cache.states.get(&seq[..base + j]).expect("刚算过");
                total += (self.logit(tok, &state.y) - state.lse) as f64;
            }
            let mut stop = 0.0f64;
            if let Some(end) = end {
                let state = cache.states.get(seq.as_slice()).expect("刚算过");
                let logits: Vec<f32> = end.iter().map(|&t| self.logit(t, &state.y)).collect();
                let max = logits.iter().copied().fold(f32::NEG_INFINITY, f32::max);
                let sum: f32 = logits.iter().map(|v| (v - max).exp()).sum();
                stop = (max + sum.ln() - state.lse) as f64;
            }
            out[*i] = (total, stop);
        }
        if cache.states.len() > self.cache_cap {
            cache.evict();
        }
        out
    }

    /// 接在 prefix 后面、下一个字是 ch 的 log 概率（只算一步，同一个前缀算过就是查表）。
    /// 联想用它按「接得上」排候选词：只看词的第一个字，几十个候选也只算一次前向。
    pub fn next_char_logprob(&self, prefix: &[u32], ch: char) -> f32 {
        if prefix.is_empty() || prefix.len() >= self.dims.max_pos {
            return 0.0;
        }
        let Ok(mut cache) = self.cache.lock() else {
            return 0.0;
        };
        cache.clock += 1;
        self.ensure(&mut cache, prefix);
        let Some(state) = cache.states.get(prefix) else {
            return 0.0;
        };
        let lp = self.logit(self.token(ch), &state.y) - state.lse;
        if cache.states.len() > self.cache_cap {
            cache.evict();
        }
        lp
    }

    /// 下一个字的 log 概率分布里最大的几个（调试用）。
    pub fn top_next(&self, prefix: &[u32], k: usize) -> Vec<(char, f32)> {
        let Ok(mut cache) = self.cache.lock() else {
            return Vec::new();
        };
        cache.clock += 1;
        self.ensure(&mut cache, prefix);
        let state = cache.states.get(prefix).expect("刚算过");
        let inverse: HashMap<u32, char> = self.vocab.iter().map(|(&c, &i)| (i, c)).collect();
        let mut all: Vec<(u32, f32)> = (0..self.vocab_size as u32)
            .map(|t| (t, self.logit(t, &state.y) - state.lse))
            .collect();
        all.sort_by(|a, b| b.1.total_cmp(&a.1));
        all.into_iter()
            .filter_map(|(t, lp)| inverse.get(&t).map(|&c| (c, lp)))
            .take(k)
            .collect()
    }

    fn logit(&self, tok: u32, y: &[f32]) -> f32 {
        let d = self.dims.d;
        let t = (tok as usize).min(self.vocab_size - 1);
        match &self.wte {
            Mat::F32(w) => dot(&w[t * d..(t + 1) * d], y),
            Mat::F16(w) => {
                let mut row = vec![0.0f32; d];
                widen(&w[t * d..(t + 1) * d], &mut row);
                dot(&row, y)
            }
        }
    }

    /// 保证 seq 和它所有前缀的状态都在缓存里。
    fn ensure(&self, cache: &mut Cache, seq: &[u32]) {
        self.ensure_many(cache, &[seq]);
    }

    /// 保证每个 seq 和它们所有前缀的状态都在缓存里。缺的按长度一层一层补，同一层的一起算（[`Nnlm::step_many`]）。
    fn ensure_many(&self, cache: &mut Cache, seqs: &[&[u32]]) {
        let clock = cache.clock;
        // 要算的前缀：(长度, 属于哪个 seq)，同样的前缀只算一次
        let mut todo: Vec<(usize, usize)> = Vec::new();
        for (n, seq) in seqs.iter().enumerate() {
            let mut have = seq.len();
            while have > 0 {
                if let Some(s) = cache.states.get_mut(&seq[..have]) {
                    s.used = clock;
                    break;
                }
                have -= 1;
            }
            // 前面的状态也标成刚用过，免得马上被清掉
            for i in 1..have {
                if let Some(s) = cache.states.get_mut(&seq[..i]) {
                    s.used = clock;
                }
            }
            for end in (have + 1)..=seq.len() {
                let dup = todo
                    .iter()
                    .any(|&(e, m)| e == end && seqs[m][..end] == seq[..end]);
                if !dup {
                    todo.push((end, n));
                }
            }
        }
        todo.sort_by_key(|&(end, n)| (end, n));
        let mut at = 0;
        while at < todo.len() {
            let end = todo[at].0;
            let level = todo[at..].iter().take_while(|t| t.0 == end).count();
            let batch = &todo[at..at + level];
            at += level;
            let states = {
                let items: Vec<(u32, Vec<&State>)> = batch
                    .iter()
                    .map(|&(end, n)| {
                        let seq = seqs[n];
                        let past = (1..end)
                            .map(|i| cache.states.get(&seq[..i]).expect("前缀已算"))
                            .collect();
                        (seq[end - 1], past)
                    })
                    .collect();
                self.step_many(&items, end - 1, clock)
            };
            for (&(end, n), state) in batch.iter().zip(states) {
                cache.states.insert(seqs[n][..end].to_vec(), state);
            }
        }
    }

    /// 同一个位置 `pos` 上的几步前向（每步：这个字、它前面各字的状态）一起算。
    ///
    /// 每步的每个数和单独算时完全一样（同样的运算、同样的先后），只是矩阵乘时每行权重读一次、
    /// 给这几步各乘一遍：权重十几 MB，一步一步算时每步都要从内存里重新读一遍。
    fn step_many(&self, items: &[(u32, Vec<&State>)], pos: usize, clock: u64) -> Vec<State> {
        // 32 位（Windows 上 32 位应用载入的 wowtype32.dll）也一样走 AVX
        #[cfg(any(target_arch = "x86", target_arch = "x86_64"))]
        if std::arch::is_x86_feature_detected!("avx") {
            // SAFETY: 刚查过这台机器支持 AVX
            return unsafe { self.step_many_avx(items, pos, clock) };
        }
        self.step_many_impl(items, pos, clock)
    }

    /// 同 [`Nnlm::step_many_impl`]，按 AVX 编译：点积的 8 路累加正好是一个 256 位寄存器，一次乘、一次加，
    /// 不用 SSE 的两个 128 位寄存器各来一遍。只是向量宽了，每路的乘、加和先后都没变（Rust 不会自己把乘加
    /// 并成 FMA），算出来一位不差。
    #[cfg(any(target_arch = "x86", target_arch = "x86_64"))]
    #[target_feature(enable = "avx")]
    unsafe fn step_many_avx(
        &self,
        items: &[(u32, Vec<&State>)],
        pos: usize,
        clock: u64,
    ) -> Vec<State> {
        self.step_many_impl(items, pos, clock)
    }

    #[inline(always)]
    fn step_many_impl(&self, items: &[(u32, Vec<&State>)], pos: usize, clock: u64) -> Vec<State> {
        let k = items.len();
        let Dims { d, ff, .. } = self.dims;
        let mut x: Vec<Vec<f32>> = items
            .iter()
            .map(|(tok, _)| {
                let t = (*tok as usize).min(self.vocab_size - 1);
                (0..d)
                    .map(|i| self.wte.get(t * d + i) + self.wpe[pos * d + i])
                    .collect()
            })
            .collect();
        let mut kv = vec![vec![0.0f32; self.layers.len() * 2 * d]; k];
        let mut a = vec![vec![0.0f32; d]; k];
        let mut qkv = vec![vec![0.0f32; 3 * d]; k];
        let mut o = vec![vec![0.0f32; d]; k];
        let mut h = vec![vec![0.0f32; ff]; k];
        for (l, layer) in self.layers.iter().enumerate() {
            for b in 0..k {
                layer_norm(&x[b], &layer.ln1_g, &layer.ln1_b, &mut a[b]);
            }
            matvec_many(&layer.attn_w, &layer.attn_b, &a, &mut qkv, false);
            for (b, (_, past)) in items.iter().enumerate() {
                let (q, rest) = qkv[b].split_at(d);
                let (key, v) = rest.split_at(d);
                kv[b][(l * 2) * d..(l * 2 + 1) * d].copy_from_slice(key);
                kv[b][(l * 2 + 1) * d..(l * 2 + 2) * d].copy_from_slice(v);
                attend(&self.dims, l, q, key, v, past, &mut o[b]);
            }
            matvec_many(&layer.proj_w, &layer.proj_b, &o, &mut x, true);
            for b in 0..k {
                layer_norm(&x[b], &layer.ln2_g, &layer.ln2_b, &mut a[b]);
            }
            matvec_many(&layer.fc_w, &layer.fc_b, &a, &mut h, false);
            for hb in h.iter_mut() {
                hb.iter_mut().for_each(|v| *v = gelu(*v));
            }
            matvec_many(&layer.out_w, &layer.out_b, &h, &mut x, true);
        }
        let mut y = vec![vec![0.0f32; d]; k];
        for b in 0..k {
            layer_norm(&x[b], &self.lnf_g, &self.lnf_b, &mut y[b]);
        }
        // log-sum-exp over 全部词表
        let mut logits = vec![vec![0.0f32; self.vocab_size]; k];
        mat_dots(&self.wte, &y, &mut logits);
        kv.into_iter()
            .zip(y)
            .zip(logits)
            .map(|((kv, y), logits)| {
                let max = logits.iter().copied().fold(f32::NEG_INFINITY, f32::max);
                let sum: f32 = logits.iter().map(|v| (v - max).exp()).sum();
                State {
                    kv,
                    y,
                    lse: max + sum.ln(),
                    used: clock,
                }
            })
            .collect()
    }
}

/// 第 l 层一步的自注意力：q、k、v 是这一步的，past 是前面各字的状态；结果写进 o。
#[inline(always)]
fn attend(dims: &Dims, l: usize, q: &[f32], k: &[f32], v: &[f32], past: &[&State], o: &mut [f32]) {
    let d = dims.d;
    let head_dim = dims.head_dim();
    // 1/√每个头的维数；64 维时正好是 0.125（和以前写死的一位不差）
    let scale = 1.0 / (head_dim as f32).sqrt();
    let mut scores = vec![0.0f32; past.len() + 1];
    for head in 0..dims.heads {
        let r = head * head_dim..(head + 1) * head_dim;
        let qh = &q[r.clone()];
        for (j, p) in past.iter().enumerate() {
            let pk = &p.kv[(l * 2) * d..(l * 2 + 1) * d];
            scores[j] = dot(qh, &pk[r.clone()]) * scale;
        }
        scores[past.len()] = dot(qh, &k[r.clone()]) * scale;
        let max = scores.iter().copied().fold(f32::NEG_INFINITY, f32::max);
        let mut sum = 0.0;
        for s in scores.iter_mut() {
            *s = (*s - max).exp();
            sum += *s;
        }
        let oh = &mut o[r.clone()];
        oh.iter_mut().for_each(|x| *x = 0.0);
        for (j, p) in past.iter().enumerate() {
            let pv = &p.kv[(l * 2 + 1) * d..(l * 2 + 2) * d];
            let w = scores[j] / sum;
            for (dst, src) in oh.iter_mut().zip(&pv[r.clone()]) {
                *dst += w * src;
            }
        }
        let w = scores[past.len()] / sum;
        for (dst, src) in oh.iter_mut().zip(&v[r.clone()]) {
            *dst += w * src;
        }
    }
}

/// 对每个 b：out[b] = W·x[b] + b（`add` 时 out[b] += W·x[b] + b），W 按 [out, in] 行存。
/// 每个 out[b][r] 都是 `dot(W 第 r 行, x[b]) + b[r]`，和一个一个乘结果一样，只是每行权重读一次给所有 x 用。
#[inline(always)]
fn matvec_many(w: &Mat, bias: &[f32], x: &[Vec<f32>], out: &mut [Vec<f32>], add: bool) {
    if x.is_empty() {
        return;
    }
    let mut dots = vec![vec![0.0f32; bias.len()]; x.len()];
    mat_dots(w, x, &mut dots);
    for (ob, db) in out.iter_mut().zip(&dots) {
        for ((o, &v), &b) in ob.iter_mut().zip(db).zip(bias) {
            if add {
                *o += v + b;
            } else {
                *o = v + b;
            }
        }
    }
}

/// out[b][r] = `dot(W 第 r 行, x[b])`（W 按 [out, in] 行存，每行和 x[b] 一样长，out[b] 和 W 的行数一样长）。
/// 每个数都和单独调 [`dot`] 一位不差，只是几行、几个 x 一起算，每行权重读一次给所有 x 用。
/// 半精度存的权重在有 AVX 的 x86 上直接在寄存器里转、一次乘 8 个数（[`dots_f16_avx`]），
/// 别的按 [`ROWS`] 行一组交给编译器自己向量化。
#[inline(always)]
fn mat_dots(w: &Mat, x: &[Vec<f32>], out: &mut [Vec<f32>]) {
    let Some(first) = x.first() else {
        return;
    };
    let n = first.len();
    #[cfg(any(target_arch = "x86", target_arch = "x86_64"))]
    if let Mat::F16(bits) = w {
        if fast_widen() {
            // SAFETY: 刚查过这台机器支持 AVX 和 F16C；行数、长度在里面按切片检查
            unsafe { dots_f16_avx(bits, n, x, out) };
            return;
        }
    }
    w.blocks(n, |r, block| {
        if block.len() == n * ROWS {
            for (xb, ob) in x.iter().zip(out.iter_mut()) {
                for (j, v) in dot_rows(block, xb).into_iter().enumerate() {
                    ob[r + j] = v;
                }
            }
        } else {
            for (xb, ob) in x.iter().zip(out.iter_mut()) {
                ob[r] = dot(block, xb);
            }
        }
    });
}

/// [`mat_dots`] 的 AVX 版，权重是半精度：每次读 4 行各 8 个数、转成单精度，乘给两个 x（8 个累加器）。
/// 和 [`dot`] 一位不差：每行、每个 x 各有自己的 8 路累加，乘完再加（不用 FMA，舍入和分开算一样），
/// 8 路按顺序加起来，再按顺序加上不满 8 个的尾巴。
#[cfg(any(target_arch = "x86", target_arch = "x86_64"))]
#[target_feature(enable = "avx,f16c")]
unsafe fn dots_f16_avx(w: &[u16], n: usize, x: &[Vec<f32>], out: &mut [Vec<f32>]) {
    #[cfg(target_arch = "x86")]
    use std::arch::x86::{
        __m128i, __m256, _mm256_add_ps, _mm256_cvtph_ps, _mm256_loadu_ps, _mm256_mul_ps,
        _mm256_setzero_ps, _mm_loadu_si128,
    };
    #[cfg(target_arch = "x86_64")]
    use std::arch::x86_64::{
        __m128i, __m256, _mm256_add_ps, _mm256_cvtph_ps, _mm256_loadu_ps, _mm256_mul_ps,
        _mm256_setzero_ps, _mm_loadu_si128,
    };
    if n == 0 {
        return;
    }
    let rows = w.len() / n;
    let len = n / 8 * 8;
    let k = x.len();
    // 下面用指针读，先把长度都核对好：每个 x 正好 n 个数，每个 out 至少 rows 个
    assert!(
        out.len() >= k
            && x.iter().all(|v| v.len() == n)
            && out[..k].iter().all(|o| o.len() >= rows)
    );
    let wp = w.as_ptr();
    // 8 路累加器收尾：和 dot 一样，先按顺序把 8 路加起来，再按顺序加上尾巴
    let finish = |acc: __m256, row: usize, xb: &[f32]| -> f32 {
        // SAFETY: __m256 就是 8 个 f32
        let lanes: [f32; 8] = unsafe { std::mem::transmute(acc) };
        let mut s: f32 = lanes.iter().sum();
        for (&h, &v) in w[row * n + len..(row + 1) * n].iter().zip(&xb[len..]) {
            s += f16_to_f32(h) * v;
        }
        s
    };
    // SAFETY（下面所有的读）：r + j < rows，所以 (r + j) * n + i + 8 <= (r + j) * n + len <= w.len()；
    // i + 8 <= len <= n == x[b].len()。都不要求对齐
    let mut r = 0;
    while r + 4 <= rows {
        let p = [0, 1, 2, 3].map(|j| unsafe { wp.add((r + j) * n) });
        let mut b = 0;
        while b + 2 <= k {
            let (x0, x1) = (x[b].as_ptr(), x[b + 1].as_ptr());
            let mut a = [_mm256_setzero_ps(); 8];
            let mut i = 0;
            while i < len {
                unsafe {
                    let v0 = _mm256_loadu_ps(x0.add(i));
                    let v1 = _mm256_loadu_ps(x1.add(i));
                    for j in 0..4 {
                        let wj = _mm256_cvtph_ps(_mm_loadu_si128(p[j].add(i) as *const __m128i));
                        a[2 * j] = _mm256_add_ps(a[2 * j], _mm256_mul_ps(wj, v0));
                        a[2 * j + 1] = _mm256_add_ps(a[2 * j + 1], _mm256_mul_ps(wj, v1));
                    }
                }
                i += 8;
            }
            for j in 0..4 {
                out[b][r + j] = finish(a[2 * j], r + j, &x[b]);
                out[b + 1][r + j] = finish(a[2 * j + 1], r + j, &x[b + 1]);
            }
            b += 2;
        }
        if b < k {
            let x0 = x[b].as_ptr();
            let mut a = [_mm256_setzero_ps(); 4];
            let mut i = 0;
            while i < len {
                unsafe {
                    let v0 = _mm256_loadu_ps(x0.add(i));
                    for j in 0..4 {
                        let wj = _mm256_cvtph_ps(_mm_loadu_si128(p[j].add(i) as *const __m128i));
                        a[j] = _mm256_add_ps(a[j], _mm256_mul_ps(wj, v0));
                    }
                }
                i += 8;
            }
            for (j, &aj) in a.iter().enumerate() {
                out[b][r + j] = finish(aj, r + j, &x[b]);
            }
        }
        r += 4;
    }
    while r < rows {
        let pr = unsafe { wp.add(r * n) };
        for b in 0..k {
            let x0 = x[b].as_ptr();
            let mut a = _mm256_setzero_ps();
            let mut i = 0;
            while i < len {
                unsafe {
                    let wv = _mm256_cvtph_ps(_mm_loadu_si128(pr.add(i) as *const __m128i));
                    a = _mm256_add_ps(a, _mm256_mul_ps(wv, _mm256_loadu_ps(x0.add(i))));
                }
                i += 8;
            }
            out[b][r] = finish(a, r, &x[b]);
        }
        r += 1;
    }
}

/// 一个前缀状态占多少字节（各层的 k、v 和最后一层的输出）能存几个：[`CACHE_BYTES`] 的预算，至少 500 个。
fn cache_cap(dims: Dims) -> usize {
    let state = 4 * (dims.layers * 2 * dims.d + dims.d);
    (CACHE_BYTES / state.max(1)).max(500)
}

/// 半精度能不能存着、用的时候再转（[`Mat::F16`]）：x86 上 CPU 有 F16C（2013 年以后的几乎都有）。
/// 别的机器上逐个软件转太慢，载入时就转成单精度。
fn fast_widen() -> bool {
    #[cfg(any(target_arch = "x86", target_arch = "x86_64"))]
    {
        std::arch::is_x86_feature_detected!("f16c") && std::arch::is_x86_feature_detected!("avx")
    }
    #[cfg(not(any(target_arch = "x86", target_arch = "x86_64")))]
    {
        false
    }
}

/// 半精度转单精度（精确），dst 和 src 一样长。有 F16C 时一次转 8 个，没有就逐个转（只有测试会走到）。
#[inline]
fn widen(src: &[u16], dst: &mut [f32]) {
    debug_assert_eq!(src.len(), dst.len());
    #[cfg(any(target_arch = "x86", target_arch = "x86_64"))]
    if fast_widen() {
        // SAFETY: 刚查过这台机器支持 F16C 和 AVX
        unsafe { widen_f16c(src, dst) };
        return;
    }
    for (d, &h) in dst.iter_mut().zip(src) {
        *d = f16_to_f32(h);
    }
}

#[cfg(any(target_arch = "x86", target_arch = "x86_64"))]
#[target_feature(enable = "avx,f16c")]
unsafe fn widen_f16c(src: &[u16], dst: &mut [f32]) {
    #[cfg(target_arch = "x86")]
    use std::arch::x86::{__m128i, _mm256_cvtph_ps, _mm256_storeu_ps, _mm_loadu_si128};
    #[cfg(target_arch = "x86_64")]
    use std::arch::x86_64::{__m128i, _mm256_cvtph_ps, _mm256_storeu_ps, _mm_loadu_si128};
    let n = src.len().min(dst.len());
    let mut i = 0;
    while i + 8 <= n {
        // SAFETY: i + 8 <= n，读 8 个 u16、写 8 个 f32 都在两个切片里
        unsafe {
            let h = _mm_loadu_si128(src.as_ptr().add(i) as *const __m128i);
            _mm256_storeu_ps(dst.as_mut_ptr().add(i), _mm256_cvtph_ps(h));
        }
        i += 8;
    }
    while i < n {
        dst[i] = f16_to_f32(src[i]);
        i += 1;
    }
}

/// [`dot_rows`] 一次算几行。
const ROWS: usize = 4;

/// `block` 是连着的 [`ROWS`] 行（每行和 x 一样长），返回每行和 x 的 [`dot`]，每个数和单独调 `dot` 一位不差：
/// 每行还是自己的 8 路累加、同样的先后，只是几行交错着算。单独一个点积每一步都要等上一步的加法，
/// 几行交错时互不等待（#227）。
#[inline(always)]
fn dot_rows(block: &[f32], x: &[f32]) -> [f32; ROWS] {
    let n = x.len();
    let len = n / 8 * 8;
    let (r0, rest) = block.split_at(n);
    let (r1, rest) = rest.split_at(n);
    let (r2, r3) = rest.split_at(n);
    let rows = [r0, r1, r2, &r3[..n]];
    let (mut a0, mut a1, mut a2, mut a3) = ([0.0f32; 8], [0.0f32; 8], [0.0f32; 8], [0.0f32; 8]);
    let chunks = x[..len]
        .chunks_exact(8)
        .zip(r0[..len].chunks_exact(8))
        .zip(r1[..len].chunks_exact(8))
        .zip(r2[..len].chunks_exact(8))
        .zip(r3[..len].chunks_exact(8));
    for ((((xc, c0), c1), c2), c3) in chunks {
        for i in 0..8 {
            a0[i] += c0[i] * xc[i];
            a1[i] += c1[i] * xc[i];
            a2[i] += c2[i] * xc[i];
            a3[i] += c3[i] * xc[i];
        }
    }
    let acc = [a0, a1, a2, a3];
    std::array::from_fn(|j| {
        let mut s: f32 = acc[j].iter().sum();
        for (a, b) in rows[j][len..].iter().zip(&x[len..]) {
            s += a * b;
        }
        s
    })
}

impl Cache {
    /// 清掉最久没用的一半。
    fn evict(&mut self) {
        let mut ages: Vec<u64> = self.states.values().map(|s| s.used).collect();
        ages.sort_unstable();
        let cut = ages[ages.len() / 2];
        self.states.retain(|_, s| s.used > cut);
    }
}

#[inline(always)]
fn dot(a: &[f32], b: &[f32]) -> f32 {
    let mut acc = [0.0f32; 8];
    let (ca, ra) = a.split_at(a.len() / 8 * 8);
    let (cb, rb) = b.split_at(ca.len());
    for (x, y) in ca.chunks_exact(8).zip(cb.chunks_exact(8)) {
        for i in 0..8 {
            acc[i] += x[i] * y[i];
        }
    }
    let mut s: f32 = acc.iter().sum();
    for (x, y) in ra.iter().zip(rb) {
        s += x * y;
    }
    s
}

#[inline(always)]
fn layer_norm(x: &[f32], g: &[f32], b: &[f32], out: &mut [f32]) {
    let n = x.len() as f32;
    let mean = x.iter().sum::<f32>() / n;
    let var = x.iter().map(|v| (v - mean) * (v - mean)).sum::<f32>() / n;
    let inv = 1.0 / (var + 1e-5).sqrt();
    for i in 0..x.len() {
        out[i] = (x[i] - mean) * inv * g[i] + b[i];
    }
}

#[inline(always)]
fn gelu(x: f32) -> f32 {
    const C: f32 = 0.797_884_6; // sqrt(2/pi)
    0.5 * x * (1.0 + (C * (x + 0.044715 * x * x * x)).tanh())
}

const WTNN_MAGIC: &[u8; 4] = b"WTNN";

/// IEEE 754 半精度 -> 单精度。
fn f16_to_f32(h: u16) -> f32 {
    let sign = ((h >> 15) as u32) << 31;
    let exp = ((h >> 10) & 0x1f) as u32;
    let frac = (h & 0x3ff) as u32;
    let bits = match exp {
        0 if frac == 0 => sign,
        0 => {
            // 非规格化数：规格化以后再拼
            let mut e = 127 - 15 + 1;
            let mut f = frac;
            while f & 0x400 == 0 {
                f <<= 1;
                e -= 1;
            }
            sign | (e << 23) | ((f & 0x3ff) << 13)
        }
        0x1f => sign | 0x7f80_0000 | (frac << 13),
        _ => sign | ((exp + 127 - 15) << 23) | (frac << 13),
    };
    f32::from_bits(bits)
}

fn u32_at(d: &[u8], at: usize) -> Result<u32> {
    let b = d
        .get(at..at.checked_add(4).context("越界")?)
        .context("越界")?;
    Ok(u32::from_le_bytes([b[0], b[1], b[2], b[3]]))
}

fn u16_at(d: &[u8], at: usize) -> Result<u16> {
    let b = d
        .get(at..at.checked_add(2).context("越界")?)
        .context("越界")?;
    Ok(u16::from_le_bytes([b[0], b[1]]))
}

/// 字表哈希表：TFLite 段后面第一个 `flags=0x80000001` 的表。
///
/// 表头：flags u32、桶数 u32，然后每桶一个相对表头的 u32 偏移。每桶：n、n 个哈希、
/// n 个 u16（各值的累计结束偏移）、值字节。字的值是 `04 01 <u16 码位> <u8 编号>` 或
/// `14 01 <u16 码位> <u16 编号>`；`<s>` 这类特殊符号的值是别的格式，跳过（编号是约定好的）。
fn read_vocab(data: &[u8], from: usize) -> Result<HashMap<char, u32>> {
    let mut at = from;
    let table = loop {
        if at + 12 > data.len() || at > from + 4096 {
            bail!("找不到字表");
        }
        let flags = u32_at(data, at)?;
        let buckets = u32_at(data, at + 4)? as usize;
        if flags == 0x8000_0001 && (1000..100_000).contains(&buckets) {
            break at;
        }
        at += 1;
    };
    let buckets = u32_at(data, table + 4)? as usize;
    let mut vocab = HashMap::new();
    for b in 0..buckets {
        let off = u32_at(data, table + 8 + 4 * b)? as usize;
        let base = table + off;
        let n = u32_at(data, base)? as usize;
        let ends = base + 4 + 4 * n;
        let values = ends + 2 * n;
        let mut prev = 0usize;
        for i in 0..n {
            let end = u16_at(data, ends + 2 * i)? as usize;
            let v = data
                .get(values + prev..values + end)
                .context("字表值越界")?;
            prev = end;
            let (cp, id) = match v {
                [0x04, 0x01, a, b, id] => (u16::from_le_bytes([*a, *b]) as u32, *id as u32),
                [0x14, 0x01, a, b, i0, i1] => (
                    u16::from_le_bytes([*a, *b]) as u32,
                    u16::from_le_bytes([*i0, *i1]) as u32,
                ),
                _ => continue,
            };
            if let Some(ch) = char::from_u32(cp) {
                vocab.insert(ch, id);
            }
        }
    }
    if vocab.len() < 1000 {
        bail!("字表只读出 {} 个字", vocab.len());
    }
    Ok(vocab)
}

// ---- 最小的 TFLite（FlatBuffers）读取：只取 float32 常量张量的名字、形状和数据 ----

struct Fb<'a> {
    d: &'a [u8],
}

impl<'a> Fb<'a> {
    fn u32(&self, at: usize) -> Result<u32> {
        u32_at(self.d, at)
    }
    /// 表的第 field 个字段的位置（没有这个字段返回 None）。
    fn field(&self, table: usize, field: usize) -> Result<Option<usize>> {
        let soff = self.u32(table)? as i32;
        let vt = usize::try_from(table as i64 - soff as i64).context("vtable 越界")?;
        let vt_len = u16_at(self.d, vt)? as usize;
        let slot = 4 + 2 * field;
        if slot + 2 > vt_len {
            return Ok(None);
        }
        let off = u16_at(self.d, vt + slot)? as usize;
        Ok((off != 0).then_some(table + off))
    }
    fn deref(&self, at: usize) -> Result<usize> {
        at.checked_add(self.u32(at)? as usize).context("表偏移越界")
    }
    fn table_field(&self, table: usize, field: usize) -> Result<Option<usize>> {
        match self.field(table, field)? {
            Some(at) => Ok(Some(self.deref(at)?)),
            None => Ok(None),
        }
    }
    /// 向量：(元素起点, 长度)。
    fn vector(&self, table: usize, field: usize) -> Result<Option<(usize, usize)>> {
        match self.table_field(table, field)? {
            Some(v) => Ok(Some((v + 4, self.u32(v)? as usize))),
            None => Ok(None),
        }
    }
}

#[allow(clippy::type_complexity)]
fn read_tflite_tensors(d: &[u8]) -> Result<HashMap<String, (Vec<usize>, Vec<f32>)>> {
    let fb = Fb { d };
    let root = fb.deref(0)?;
    let (subgraphs, n_sub) = fb.vector(root, 2)?.context("没有 subgraphs")?;
    let (buffers, n_buf) = fb.vector(root, 4)?.context("没有 buffers")?;
    if n_sub == 0 {
        bail!("subgraphs 为空");
    }
    let sub = fb.deref(subgraphs)?;
    let (tensors, n_t) = fb.vector(sub, 0)?.context("没有 tensors")?;
    let mut out = HashMap::new();
    for i in 0..n_t {
        let t = fb.deref(tensors + 4 * i)?;
        // Tensor: shape(0) type(1) buffer(2) name(3)
        let ty = match fb.field(t, 1)? {
            Some(at) => *d.get(at).context("越界")?,
            None => 0,
        };
        if ty != 0 {
            continue; // 只要 FLOAT32
        }
        let buf_idx = match fb.field(t, 2)? {
            Some(at) => fb.u32(at)? as usize,
            None => 0,
        };
        if buf_idx == 0 || buf_idx >= n_buf {
            continue;
        }
        let buffer = fb.deref(buffers + 4 * buf_idx)?;
        let Some((data_at, len)) = fb.vector(buffer, 0)? else {
            continue;
        };
        if len == 0 || len % 4 != 0 {
            continue;
        }
        let name = match fb.table_field(t, 3)? {
            Some(s) => {
                let n = fb.u32(s)? as usize;
                String::from_utf8_lossy(d.get(s + 4..s + 4 + n).context("越界")?).into_owned()
            }
            None => continue,
        };
        let shape = match fb.vector(t, 0)? {
            Some((at, n)) => (0..n)
                .map(|j| fb.u32(at + 4 * j).map(|v| v as usize))
                .collect::<Result<Vec<_>>>()?,
            None => Vec::new(),
        };
        let bytes = d.get(data_at..data_at + len).context("张量数据越界")?;
        let values: Vec<f32> = bytes
            .chunks_exact(4)
            .map(|b| f32::from_le_bytes([b[0], b[1], b[2], b[3]]))
            .collect();
        if values.iter().any(|value| !value.is_finite()) {
            bail!("TFLite 权重里有非有限数");
        }
        out.insert(name, (shape, values));
    }
    Ok(out)
}

#[cfg(test)]
fn f32_to_f16(v: f32) -> u16 {
    // 测试里只用到规格化的数（和 0），截断就够
    let bits = v.to_bits();
    let sign = ((bits >> 16) & 0x8000) as u16;
    if v == 0.0 {
        return sign;
    }
    let exp = ((bits >> 23) & 0xff) as i32 - 127 + 15;
    sign | ((exp as u16) << 10) | ((bits >> 13) & 0x3ff) as u16
}

/// 测试用的 WTNN 文件：每一步「下一个是什么」都一样，和前面是什么无关。字表是 `known`（logit 0），
/// `<unk>` 的 logit 是 `unk`，别的编号 0（词表 1100）。
///
/// 做法：最后的 LayerNorm 增益全 0、偏置是第一维 1，输出恒等于这个偏置；输出层和字向量共用，
/// 第 t 个字向量的第一维就是 t 的 logit。其余权重全 0。
#[cfg(test)]
pub(crate) fn fixed_wtnn(known: &[char], unk: f32) -> Vec<u8> {
    let Dims {
        d,
        ff,
        layers,
        max_pos,
        ..
    } = Dims::V1;
    let vocab_size = 1100usize;
    let mut blob = Vec::new();
    blob.extend_from_slice(b"WTNN");
    blob.extend_from_slice(&1u32.to_le_bytes());
    let meta = "wowtype-data: nnlm.bin 2026.1.1.0 test\n{\"name\":\"wowtype-nnlm\"}".as_bytes();
    blob.extend_from_slice(&(meta.len() as u32).to_le_bytes());
    blob.extend_from_slice(meta);
    for v in [vocab_size as u32, known.len() as u32] {
        blob.extend_from_slice(&v.to_le_bytes());
    }
    for (i, &c) in known.iter().enumerate() {
        blob.extend_from_slice(&(c as u32).to_le_bytes());
        blob.extend_from_slice(&(BOS + 1 + i as u32).to_le_bytes());
    }
    let mut push = |v: f32| blob.extend_from_slice(&f32_to_f16(v).to_le_bytes());
    for t in 0..vocab_size {
        push(if t == UNK as usize { unk } else { 0.0 });
        (1..d).for_each(|_| push(0.0));
    }
    let per_layer = 4 * d + 3 * d * d + 3 * d + d * d + d + 2 * ff * d + ff + d;
    (0..max_pos * d + layers * per_layer + d).for_each(|_| push(0.0));
    push(1.0);
    (1..d).for_each(|_| push(0.0));
    blob
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn malformed_tflite_offsets_return_an_error_instead_of_panicking() {
        let mut data = vec![1];
        data.extend(8u32.to_le_bytes());
        data.extend(4u32.to_le_bytes());
        data.extend(5u32.to_le_bytes());
        data.resize(16, 0);
        assert!(Nnlm::from_bytes(&data).is_err());
    }

    #[test]
    fn half_precision() {
        for v in [0.0f32, 1.0, -2.5, 0.000_061_035_156, 65504.0, 0.333_251_95] {
            assert_eq!(f16_to_f32(f32_to_f16(v)), v, "{v}");
        }
        assert_eq!(f16_to_f32(0x0001), 5.960_464_5e-8); // 最小的非规格化数
        assert!(f16_to_f32(0x7c00).is_infinite());
    }

    /// 随机权重的 WTNN 文件：字表只有「你」「好」「我」「说」。
    fn random_wtnn() -> Vec<u8> {
        random_wtnn_with(Dims::V1)
    }

    /// 同 [`random_wtnn`]，尺寸不是 [`Dims::V1`] 时写成版本 2。
    fn random_wtnn_with(dims: Dims) -> Vec<u8> {
        let Dims {
            d,
            ff,
            layers,
            max_pos,
            ..
        } = dims;
        let vocab_size = 1100usize;
        let mut blob = Vec::new();
        blob.extend_from_slice(b"WTNN");
        let v1 = dims == Dims::V1;
        blob.extend_from_slice(&(if v1 { 1u32 } else { 2 }).to_le_bytes());
        let meta = "wowtype-data: nnlm.bin 2026.1.1.0 test\n{\"name\":\"wowtype-nnlm\"}".as_bytes();
        blob.extend_from_slice(&(meta.len() as u32).to_le_bytes());
        blob.extend_from_slice(meta);
        if !v1 {
            for v in [d, dims.heads, ff, layers, max_pos] {
                blob.extend_from_slice(&(v as u32).to_le_bytes());
            }
        }
        let chars = [
            ('你' as u32, 3u32),
            ('好' as u32, 4),
            ('我' as u32, 5),
            ('说' as u32, 6),
            ('，' as u32, 7),
            ('。' as u32, 8),
        ];
        for v in [vocab_size as u32, chars.len() as u32] {
            blob.extend_from_slice(&v.to_le_bytes());
        }
        for (cp, id) in chars {
            blob.extend_from_slice(&cp.to_le_bytes());
            blob.extend_from_slice(&id.to_le_bytes());
        }
        let per_layer = 4 * d + 3 * d * d + 3 * d + d * d + d + 2 * ff * d + ff + d;
        let total = vocab_size * d + max_pos * d + layers * per_layer + 2 * d;
        let mut seed = 7u32;
        for _ in 0..total {
            seed = seed.wrapping_mul(1_103_515_245).wrapping_add(12345);
            let v = ((seed >> 8) % 2001) as f32 / 1000.0 - 1.0;
            blob.extend_from_slice(&f32_to_f16(v * 0.05).to_le_bytes());
        }
        blob
    }

    /// 测试用的固定模型：不管前面是什么，`<unk>` 都比字表里的字高出给的 logit。
    #[test]
    fn fixed_wtnn_scores_as_given() {
        let model = Nnlm::from_bytes(&fixed_wtnn(&['你', '好'], 3.0)).expect("读得出来");
        let prefix = model.context_tokens("随便");
        let known = model.next_char_logprob(&prefix, '你');
        let unk = model.next_char_logprob(&prefix, '丨');
        assert!(((unk - known) - 3.0).abs() < 1e-3, "{unk} {known}");
        assert_eq!(model.next_char_logprob(&prefix, '好'), known);
        assert!((model.score(&prefix, "你好") - 2.0 * f64::from(known)).abs() < 1e-3);
    }

    /// 造一个随机权重的 WTNN 文件：能读、打分是有限数、字表和说明都读出来；截断了要报错。
    #[test]
    fn reads_wtnn() {
        let vocab_size = 1100usize;
        let blob = random_wtnn();
        let model = Nnlm::from_bytes(&blob).expect("读得出来");
        assert_eq!(model.vocab_size(), vocab_size);
        assert_eq!(model.token('你'), 3);
        assert_eq!(model.token('他'), UNK);
        assert!(model
            .meta()
            .unwrap()
            .starts_with("wowtype-data: nnlm.bin 2026.1.1.0"));
        assert!(model.meta().is_some_and(|m| m.contains("2026.1.1.0")));
        let s = model.score(&model.context_tokens("我说"), "你好");
        assert!(s.is_finite() && s < 0.0, "{s}");
        assert!(Nnlm::from_bytes(&blob[..blob.len() / 2]).is_err());
        let mut bad = blob.clone();
        bad[4] = 9;
        assert!(Nnlm::from_bytes(&bad).is_err());
    }

    /// 版本 2：文件头里带尺寸，别的尺寸也读得出来、打分正常；尺寸说不通的不读。
    #[test]
    fn reads_wtnn_v2() {
        let dims = Dims {
            d: 96,
            heads: 3,
            ff: 192,
            layers: 2,
            max_pos: 128,
        };
        let blob = random_wtnn_with(dims);
        assert_eq!(u32::from_le_bytes([blob[4], blob[5], blob[6], blob[7]]), 2);
        let model = Nnlm::from_bytes(&blob).expect("读得出来");
        assert_eq!(model.dims(), dims);
        assert_eq!(model.token('好'), 4);
        let ctx = model.context_tokens("我说");
        let s = model.score(&ctx, "你好");
        assert!(s.is_finite() && s < 0.0, "{s}");
        // 一起算和一句一句算一位不差
        let texts = ["你好", "你好我说", "说"];
        let together = model.score_many(&ctx, &texts);
        for (t, v) in texts.iter().zip(&together) {
            let fresh = Nnlm::from_bytes(&blob).unwrap();
            assert_eq!(v.to_bits(), fresh.score(&ctx, t).to_bits(), "{t}");
        }
        assert!(Nnlm::from_bytes(&blob[..blob.len() - 2]).is_err());
        // 头数除不尽宽、层数是 0：报错，不越界
        for bad in [Dims { heads: 5, ..dims }, Dims { layers: 0, ..dims }] {
            assert!(Nnlm::from_bytes(&random_wtnn_with(bad)).is_err(), "{bad:?}");
        }
        // 版本 1 的模型尺寸还是 V1
        assert_eq!(Nnlm::from_bytes(&random_wtnn()).unwrap().dims(), Dims::V1);
    }

    /// 「在这儿停下」：整句的分和 score_many 一位不差；停下的概率是下一个为 <s>、「，」「。」的概率之和
    /// （按老办法一个一个算再加起来）；字表里没有的标点不算。
    #[test]
    fn end_logprob_is_sum_over_stops() {
        let blob = random_wtnn_with(Dims {
            d: 96,
            heads: 3,
            ff: 192,
            layers: 2,
            max_pos: 128,
        });
        let model = Nnlm::from_bytes(&blob).unwrap();
        assert_eq!(model.end_tokens(), vec![BOS, 7, 8]);
        let ctx = model.context_tokens("我说");
        let texts = ["你好", "你好我说", "说"];
        let with_end = model.score_many_end(&ctx, &texts);
        let fresh = Nnlm::from_bytes(&blob).unwrap();
        let plain = fresh.score_many(&ctx, &texts);
        for ((text, (score, stop)), plain) in texts.iter().zip(&with_end).zip(&plain) {
            assert_eq!(score.to_bits(), plain.to_bits(), "{text}");
            let mut full = ctx.clone();
            full.extend(text.chars().map(|c| fresh.token(c)));
            let parts = [
                fresh.score_tokens(&full, &[BOS]),
                fresh.next_char_logprob(&full, '，') as f64,
                fresh.next_char_logprob(&full, '。') as f64,
            ];
            let expected = parts.iter().map(|p| p.exp()).sum::<f64>().ln();
            assert!(
                *stop < 0.0 && (stop - expected).abs() < 1e-4,
                "{text}: {stop} vs {expected}"
            );
        }
    }

    /// 权重按半精度原样存（Mat::F16）和载入时转成单精度（Mat::F32），算出来一位不差；转换本身和软件转的一样。
    #[test]
    fn half_storage_matches_f32() {
        for dims in [
            Dims::V1,
            // 前馈宽 203：第二个矩阵每行不是 8 的倍数、第一个的行数不是 4 的倍数
            Dims {
                d: 96,
                heads: 3,
                ff: 203,
                layers: 2,
                max_pos: 128,
            },
        ] {
            let blob = random_wtnn_with(dims);
            let model = Nnlm::from_bytes(&blob).unwrap();
            let mut f32_model = Nnlm::from_bytes(&blob).unwrap();
            let to_f32 = |m: &mut Mat| {
                if let Mat::F16(w) = m {
                    *m = Mat::F32(w.iter().map(|&h| f16_to_f32(h)).collect());
                }
            };
            to_f32(&mut f32_model.wte);
            for l in &mut f32_model.layers {
                to_f32(&mut l.attn_w);
                to_f32(&mut l.proj_w);
                to_f32(&mut l.fc_w);
                to_f32(&mut l.out_w);
            }
            let ctx = model.context_tokens("我说");
            let texts = ["你好", "你好我说", "说说你我好"];
            let a = model.score_many(&ctx, &texts);
            let b = f32_model.score_many(&ctx, &texts);
            assert_eq!(
                a.iter().map(|v| v.to_bits()).collect::<Vec<_>>(),
                b.iter().map(|v| v.to_bits()).collect::<Vec<_>>(),
                "{dims:?}"
            );
            assert_eq!(
                model.next_char_logprob(&ctx, '好').to_bits(),
                f32_model.next_char_logprob(&ctx, '好').to_bits()
            );
        }
        // 转换：所有有限的半精度数，快的和软件转的一样
        let all: Vec<u16> = (0..=u16::MAX).filter(|h| h & 0x7c00 != 0x7c00).collect();
        let mut fast = vec![0.0f32; all.len()];
        widen(&all, &mut fast);
        for (h, v) in all.iter().zip(&fast) {
            assert_eq!(v.to_bits(), f16_to_f32(*h).to_bits(), "{h:#06x}");
        }
    }

    /// 几行、几个 x 一起算的点积（半精度权重走 AVX，单精度走 ROWS 行一组）和一行一行用 dot 算的一位不差：
    /// 行数不是 4 的倍数、长度不是 8 的倍数、x 是单数个时也是。
    #[test]
    fn mat_dots_matches_dot() {
        let mut seed = 5u32;
        let mut next = || {
            seed = seed.wrapping_mul(1_103_515_245).wrapping_add(12345);
            ((seed >> 8) % 20001) as f32 / 4000.0 - 2.5
        };
        for (rows, n) in [
            (1usize, 8usize),
            (3, 5),
            (4, 16),
            (9, 13),
            (17, 203),
            (64, 384),
        ] {
            let bits: Vec<u16> = (0..rows * n).map(|_| f32_to_f16(next())).collect();
            let wide: Vec<f32> = bits.iter().map(|&h| f16_to_f32(h)).collect();
            for k in 1..=5 {
                let x: Vec<Vec<f32>> = (0..k).map(|_| (0..n).map(|_| next()).collect()).collect();
                for w in [Mat::F16(bits.clone()), Mat::F32(wide.clone())] {
                    let mut out = vec![vec![0.0f32; rows]; k];
                    mat_dots(&w, &x, &mut out);
                    for b in 0..k {
                        for r in 0..rows {
                            let want = dot(&wide[r * n..(r + 1) * n], &x[b]);
                            assert_eq!(
                                out[b][r].to_bits(),
                                want.to_bits(),
                                "rows {rows} n {n} k {k} b {b} r {r}"
                            );
                        }
                    }
                }
            }
        }
    }

    /// 几行一起算的点积和一行一行算的一位不差（长度不是 8 的倍数时也是）。
    #[test]
    fn dot_rows_matches_dot() {
        let mut seed = 11u32;
        let mut next = || {
            seed = seed.wrapping_mul(1_103_515_245).wrapping_add(12345);
            ((seed >> 8) % 20001) as f32 / 1000.0 - 10.0
        };
        for n in [1usize, 7, 8, 13, 64, 256, 1027] {
            let block: Vec<f32> = (0..n * ROWS).map(|_| next()).collect();
            let x: Vec<f32> = (0..n).map(|_| next()).collect();
            let got = dot_rows(&block, &x);
            for (j, v) in got.iter().enumerate() {
                assert_eq!(
                    v.to_bits(),
                    dot(&block[j * n..(j + 1) * n], &x).to_bits(),
                    "n={n} row {j}"
                );
            }
        }
    }

    /// 几句一起打分（同一层的前向放在一起算）和一句一句地打分、每次都从空缓存算，结果一位不差（#227）。
    #[test]
    fn scoring_together_matches_one_by_one() {
        let blob = random_wtnn();
        let texts = [
            "你好",
            "你好我说",
            "我说你好好",
            "说",
            "你我",
            "好好说说你我",
        ];
        let alone: Vec<f64> = texts
            .iter()
            .map(|t| {
                let model = Nnlm::from_bytes(&blob).unwrap();
                model.score(&model.context_tokens("我说"), t)
            })
            .collect();
        let model = Nnlm::from_bytes(&blob).unwrap();
        let ctx = model.context_tokens("我说");
        let together = model.score_many(&ctx, &texts);
        assert_eq!(
            together.iter().map(|v| v.to_bits()).collect::<Vec<_>>(),
            alone.iter().map(|v| v.to_bits()).collect::<Vec<_>>()
        );
        // 缓存里已经有一部分前缀时也一样
        let again = model.score_many(&ctx, &["你好我说你", "说说"]);
        let fresh = Nnlm::from_bytes(&blob).unwrap();
        assert_eq!(
            again[0].to_bits(),
            fresh.score(&ctx, "你好我说你").to_bits()
        );
        assert_eq!(again[1].to_bits(), fresh.score(&ctx, "说说").to_bits());
        assert_eq!(model.score_many(&ctx, &[]), Vec::<f64>::new());
        assert_eq!(model.score_many(&ctx, &[""]), vec![0.0]);
    }

    /// 本机有模型文件时才跑（模型不随仓库分发）。WOWTYPE_NNLM 可指定路径。
    fn model() -> Option<Nnlm> {
        let path = std::env::var("WOWTYPE_NNLM").ok().or_else(|| {
            let home = std::env::var("HOME").ok()?;
            Some(format!(
                "{home}/.local/share/wowtype/wetype/nlrgpt2_nnlm.bin"
            ))
        })?;
        if !Path::new(&path).exists() {
            eprintln!("没有 {path}，跳过");
            return None;
        }
        Some(Nnlm::load(path).expect("加载模型"))
    }

    #[test]
    fn matches_reference_scores() {
        let Some(m) = model() else { return };
        assert_eq!(m.vocab_size(), 5594);
        assert_eq!(m.token('，'), 4);
        assert_eq!(m.token('的'), 5);
        // 数值来自 TFLite 官方运行时（LiteRT）
        let bos = [BOS];
        let a = m.score(&bos, "我今天很开心");
        assert!((a + 15.28).abs() < 0.05, "{a}");
        let b = m.score(&bos, "我今天很开薪");
        assert!(b < a - 15.0, "{b}");
        assert!(m.score(&bos, "我在家里") > m.score(&bos, "我再家里") + 5.0);
        let ctx = m.context_tokens("今天天气");
        let top: String = m.top_next(&ctx, 3).into_iter().map(|(c, _)| c).collect();
        assert!(top.contains('好'), "{top}");
    }

    #[test]
    fn cache_gives_same_result() {
        let Some(m) = model() else { return };
        let ctx = m.context_tokens("我们明天");
        let first = m.score(&ctx, "一起去吃饭");
        let again = m.score(&ctx, "一起去吃饭");
        assert_eq!(first, again);
        m.cache.lock().unwrap().states.clear();
        let fresh = m.score(&ctx, "一起去吃饭");
        assert!((first - fresh).abs() < 1e-4);
    }
}
