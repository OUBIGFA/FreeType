//! Optional GPT-2 worker. A single replaceable request prevents slow inference
//! from building a queue behind typing. Native weights live only on this worker.
use freetype_protocol::EnhancementStatus;
use std::{
    collections::{HashMap, VecDeque},
    ffi::{c_void, CStr, CString},
    path::{Path, PathBuf},
    sync::{
        atomic::{AtomicU64, Ordering},
        Arc, Condvar, Mutex,
    },
};
use wowtype_core::enhancement::{Answer, Backend, Query};

const LEGACY_SHA: &str = "b72e0c8728e05454677373c700aba7860c8595c589d73b39683e3de2671708e3";
/// Node slots in the native KV cache (`capacity` in gpt2.cpp).
const CAPACITY: usize = 2048;
/// Upper bounds for one beam layer and for all scored beam paths; they cap
/// inference time independently of the cache budget.
const MAX_BEAM: usize = 20;
const MAX_BEAM_PATHS: usize = 1600;
type Load = unsafe extern "C" fn(*const u16, i32) -> *mut c_void;
type Free = unsafe extern "C" fn(*mut c_void);
type Token = unsafe extern "C" fn(*mut c_void, i32) -> *const i8;
type Add = unsafe extern "C" fn(*mut c_void, *const i32, *const i32, i32) -> i32;
type Clear = unsafe extern "C" fn(*mut c_void, i32) -> i32;
type Logp = unsafe extern "C" fn(*mut c_void, i32, i32) -> f32;
type Heads = unsafe extern "C" fn(*mut c_void, *const i32, i32, i32, *mut f32) -> i32;
#[link(name = "kernel32")]
unsafe extern "system" {
    fn LoadLibraryW(path: *const u16) -> *mut c_void;
    fn GetProcAddress(h: *mut c_void, name: *const i8) -> *mut c_void;
    fn FreeLibrary(h: *mut c_void) -> i32;
}
struct Native {
    lib: *mut c_void,
    model: *mut c_void,
    free: Free,
    idle: Free,
    add: Add,
    clear: Clear,
    logp: Logp,
    heads: Heads,
    tokens: HashMap<char, i32>,
    bos: i32,
    pieces: HashMap<String, i32>,
    merges: HashMap<(String, String), usize>,
    nodes: HashMap<Vec<i32>, i32>,
    count: i32,
    context: Vec<i32>,
}
impl Drop for Native {
    fn drop(&mut self) {
        unsafe {
            (self.free)(self.model);
            FreeLibrary(self.lib);
        }
    }
}
impl Native {
    fn load(path: &Path) -> Result<Self, String> {
        if !std::is_x86_feature_detected!("avx2")
            || !std::is_x86_feature_detected!("fma")
            || !std::is_x86_feature_detected!("f16c")
        {
            return Err("增强模型需要支持 AVX2、FMA 和 F16C 的处理器".into());
        }
        use std::os::windows::ffi::OsStrExt;
        let dll = std::env::current_exe()
            .map_err(|e| e.to_string())?
            .parent()
            .ok_or("无法定位增强模型运行库")?
            .join("FreeTypeEnhancement.dll");
        #[cfg(test)]
        let dll = std::env::var_os("FREETYPE_TEST_ENHANCEMENT_DLL")
            .map(PathBuf::from)
            .unwrap_or(dll);
        let wide: Vec<_> = dll.as_os_str().encode_wide().chain(Some(0)).collect();
        let lib = unsafe { LoadLibraryW(wide.as_ptr()) };
        if lib.is_null() {
            return Err("无法加载增强模型运行库；需要支持 AVX2 的处理器".into());
        }
        unsafe fn symbol<T: Copy>(lib: *mut c_void, name: &str) -> Result<T, String> {
            let name = CString::new(name).unwrap();
            let p = unsafe { GetProcAddress(lib, name.as_ptr()) };
            if p.is_null() {
                return Err("增强模型运行库版本不匹配".into());
            }
            Ok(unsafe { std::mem::transmute_copy(&p) })
        }
        let loaded = (|| unsafe {
            let load: Load = symbol(lib, "ft_model_load")?;
            let model_bos: unsafe extern "C" fn(*mut c_void) -> i32 = symbol(lib, "ft_model_bos")?;
            let merge: Token = symbol(lib, "ft_model_merge")?;
            let free: Free = symbol(lib, "ft_model_free")?;
            let idle: Free = symbol(lib, "ft_model_idle")?;
            let token: Token = symbol(lib, "ft_model_token")?;
            let add: Add = symbol(lib, "ft_model_add")?;
            let clear: Clear = symbol(lib, "ft_model_clear")?;
            let logp: Logp = symbol(lib, "ft_model_logp")?;
            let heads: Heads = symbol(lib, "ft_model_heads")?;
            let wide: Vec<_> = path.as_os_str().encode_wide().chain(Some(0)).collect();
            let model = load(wide.as_ptr(), 2);
            if model.is_null() {
                return Err("增强模型无法载入".into());
            }
            let mut tokens = HashMap::new();
            let mut pieces = HashMap::new();
            let mut merges = HashMap::new();
            let root = model_bos(model);
            let mut bos = root;
            for i in 0.. {
                let p = token(model, i);
                if p.is_null() {
                    break;
                }
                let text = CStr::from_ptr(p).to_string_lossy();
                pieces.insert(text.to_string(), i);
                if root < 0 && text == "[CLS]" {
                    bos = i;
                }
                let mut chars = text.chars();
                if let (Some(ch), None) = (chars.next(), chars.next()) {
                    tokens.insert(ch, i);
                }
            }
            for i in 0.. {
                let ptr = merge(model, i);
                if ptr.is_null() {
                    break;
                }
                if let Some((a, b)) = CStr::from_ptr(ptr).to_string_lossy().split_once(' ') {
                    merges.insert((a.into(), b.into()), i as usize);
                }
            }
            if bos < 0 {
                free(model);
                return Err("模型缺少起始词元".into());
            }
            Ok(Self {
                lib,
                model,
                free,
                idle,
                add,
                clear,
                logp,
                heads,
                tokens,
                bos,
                pieces,
                merges,
                nodes: HashMap::new(),
                count: 0,
                context: Vec::new(),
            })
        })();
        if loaded.is_err() {
            unsafe {
                FreeLibrary(lib);
            }
        }
        loaded
    }
    fn reset(&mut self) -> Result<(), String> {
        if unsafe { (self.clear)(self.model, 0) } == 0 {
            return Err("模型缓存重置失败".into());
        }
        self.nodes.clear();
        self.count = 0;
        Ok(())
    }
    fn ensure(&mut self, sequences: &[Vec<i32>]) -> Result<(), String> {
        let max = sequences.iter().map(Vec::len).max().unwrap_or(0);
        for depth in 1..=max {
            let mut missing = Vec::new();
            for s in sequences.iter().filter(|s| s.len() >= depth) {
                let p = s[..depth].to_vec();
                if !self.nodes.contains_key(&p) && !missing.contains(&p) {
                    missing.push(p);
                }
            }
            for batch in missing.chunks(128) {
                if self.count as usize + batch.len() > CAPACITY {
                    return Err("模型候选缓存已满".into());
                }
                let tokens: Vec<_> = batch.iter().map(|s| *s.last().unwrap()).collect();
                let parents: Vec<_> = batch
                    .iter()
                    .map(|s| {
                        if s.len() == 1 {
                            -1
                        } else {
                            self.nodes[&s[..s.len() - 1]]
                        }
                    })
                    .collect();
                if unsafe {
                    (self.add)(
                        self.model,
                        tokens.as_ptr(),
                        parents.as_ptr(),
                        tokens.len() as i32,
                    )
                } == 0
                {
                    return Err("模型计算失败".into());
                }
                for s in batch {
                    self.nodes.insert(s.clone(), self.count);
                    self.count += 1;
                }
            }
        }
        Ok(())
    }
    fn score(&self, sequence: &[i32], prefix: usize) -> f32 {
        (prefix..sequence.len())
            .map(|i| unsafe { (self.logp)(self.model, self.nodes[&sequence[..i]], sequence[i]) })
            .sum()
    }
    fn run(
        &mut self,
        q: &Query,
        revision: u64,
        latest: &AtomicU64,
    ) -> Result<Option<Answer>, String> {
        let result = self.run_active(q, revision, latest);
        unsafe {
            (self.idle)(self.model);
        }
        result
    }
    fn run_active(
        &mut self,
        q: &Query,
        revision: u64,
        latest: &AtomicU64,
    ) -> Result<Option<Answer>, String> {
        let mut queries = vec![q.clone()];
        for (pinyin, letters) in &q.variants {
            let mut variant = q.clone();
            variant.pinyin = pinyin.clone();
            variant.letters = letters.clone();
            variant.candidates.clear();
            variant.variants.clear();
            queries.push(variant);
        }
        let mut best: Option<(Answer, f32)> = None;
        for query in queries {
            if latest.load(Ordering::Relaxed) != revision {
                return Ok(None);
            }
            if let Some(answer) = self.run_one(&query, revision, latest)? {
                let mut prefix = self.prefix(&query.context);
                let n = prefix.len();
                prefix.extend(
                    answer
                        .text
                        .chars()
                        .filter_map(|c| self.tokens.get(&c).copied()),
                );
                self.ensure(&[prefix.clone()])?;
                let score = self.score(&prefix, n);
                if best.as_ref().is_none_or(|(_, v)| score > *v) {
                    best = Some((answer, score));
                }
            }
        }
        Ok(best.map(|(a, _)| a))
    }
    // Merge adjacent ASCII identifier pieces by the ranks published in this GGUF.
    // Chinese beam search remains constrained to the dictionary's character readings.
    fn prefix(&self, text: &str) -> Vec<i32> {
        let mut ids = vec![self.bos];
        let text: Vec<char> = text
            .chars()
            .rev()
            .take(30)
            .collect::<Vec<_>>()
            .into_iter()
            .rev()
            .collect();
        let mut chars = text.into_iter().peekable();
        while let Some(c) = chars.next() {
            if !self.merges.is_empty() && (c.is_ascii_alphanumeric() || c == '_') {
                let mut run = vec![c.to_string()];
                while let Some(next) = chars.next_if(|v| v.is_ascii_alphanumeric() || *v == '_') {
                    run.push(next.to_string());
                }
                while let Some((i, _)) = run
                    .windows(2)
                    .enumerate()
                    .filter_map(|(i, w)| {
                        self.merges
                            .get(&(w[0].clone(), w[1].clone()))
                            .map(|r| (i, *r))
                    })
                    .min_by_key(|(_, r)| *r)
                {
                    let right = run.remove(i + 1);
                    run[i].push_str(&right);
                }
                ids.extend(run.iter().filter_map(|p| self.pieces.get(p).copied()));
            } else if let Some(id) = self.tokens.get(&c) {
                ids.push(*id);
            }
        }
        ids
    }

    fn preference(&mut self, context: &str, left: &str, right: &str) -> Result<f32, String> {
        // Compare alternatives within each model; their raw probability scales differ.
        let prefix = self.prefix(context);
        let mut seqs = Vec::new();
        for text in [left, right] {
            let Some(ids) = text
                .chars()
                .map(|c| self.tokens.get(&c).copied())
                .collect::<Option<Vec<_>>>()
            else {
                return Ok(0.0);
            };
            let mut seq = prefix.clone();
            seq.extend(ids);
            seqs.push(seq);
        }
        if self.count as usize + seqs.iter().map(Vec::len).sum::<usize>() > CAPACITY {
            self.reset()?;
        }
        self.ensure(&seqs)?;
        let margin = self.score(&seqs[0], prefix.len()) - self.score(&seqs[1], prefix.len());
        unsafe {
            (self.idle)(self.model);
        }
        Ok((margin / 2.0).tanh())
    }
    fn run_one(
        &mut self,
        q: &Query,
        revision: u64,
        latest: &AtomicU64,
    ) -> Result<Option<Answer>, String> {
        let prefix = self.prefix(&q.context);
        let len = q.letters.len().max(1);
        // Reserve worst-case cache paths before searching: the context, every
        // dictionary candidate, the block-preserving sentence and each beam
        // layer. Long input narrows the beam instead of overflowing the cache;
        // overflow would otherwise disable the model for all later queries.
        let reserved = prefix.len() + len * (q.candidates.len() + 1);
        let width = (CAPACITY.saturating_sub(reserved) / len)
            .min(MAX_BEAM_PATHS / len)
            .min(MAX_BEAM);
        if width == 0 {
            return Ok(None);
        }
        if self.context != prefix || self.count as usize + reserved + len * width > CAPACITY {
            self.reset()?;
            self.context = prefix.clone();
        }
        self.ensure(&[prefix.clone()])?;
        let mut beam = vec![(String::new(), prefix.clone(), 0f32)];
        // Candidate generation is constrained by the existing dictionary's real
        // readings; it never emits unrelated free-form language-model text.
        // 有完整双字词时先在已有候选中消歧，避免仅靠两个单字拼出未经词库支持的首选。
        let whole_pair =
            len == 2 && q.blocks.len() == 1 && q.blocks.first() == q.candidates.first();
        for choices in &q.letters {
            if whole_pair {
                beam.clear();
                break;
            }
            if latest.load(Ordering::Relaxed) != revision {
                return Ok(None);
            }
            let mut next = Vec::new();
            for (text, seq, score) in &beam {
                let node = self.nodes[seq];
                for ch in choices {
                    if let Some(&id) = self.tokens.get(ch) {
                        let mut s = seq.clone();
                        s.push(id);
                        next.push((
                            format!("{text}{ch}"),
                            s,
                            *score + unsafe { (self.logp)(self.model, node, id) },
                        ));
                    }
                }
            }
            next.sort_by(|a, b| b.2.total_cmp(&a.2));
            next.truncate(width);
            if next.is_empty() {
                beam.clear();
                break;
            }
            self.ensure(&next.iter().map(|x| x.1.clone()).collect::<Vec<_>>())?;
            beam = next;
        }
        let mut all: Vec<_> = beam.into_iter().map(|(t, s, _)| (t, s)).collect();
        for text in &q.candidates {
            let ids: Option<Vec<_>> = text.chars().map(|c| self.tokens.get(&c).copied()).collect();
            // Results are split into words by syllable index, so a candidate
            // whose characters cannot align one-to-one with the readings
            // (e.g. a name with a middle dot) cannot become the model answer.
            if let Some(ids) = ids.filter(|ids| ids.len() == q.letters.len()) {
                let mut seq = prefix.clone();
                seq.extend(ids);
                if !all.iter().any(|(t, _)| t == text) {
                    all.push((text.clone(), seq));
                }
            }
        }
        self.ensure(&all.iter().map(|x| x.1.clone()).collect::<Vec<_>>())?;
        let scores: Vec<_> = all
            .iter()
            .map(|(_, seq)| self.score(seq, prefix.len()))
            .collect();
        let Some(best) = (0..all.len()).max_by(|&a, &b| scores[a].total_cmp(&scores[b])) else {
            return Ok(None);
        };
        let (mut text, mut seq) = all[best].clone();
        // Keep established word blocks when the competing sentence distribution
        // still supports them. This is confidence over alternatives, not a claim
        // that any displayed word is certainly correct.
        if q.candidates
            .first()
            .is_some_and(|s| q.blocks.concat() == *s)
        {
            let mut chars: Vec<_> = text.chars().collect();
            let max = scores[best];
            let weights: Vec<_> = scores.iter().map(|s| (*s - max).exp()).collect();
            let total: f32 = weights.iter().sum();
            let mut at = 0;
            for word in &q.blocks {
                let n = word.chars().count();
                if at + n > chars.len() {
                    break;
                }
                let mass: f32 = all
                    .iter()
                    .zip(&weights)
                    .filter(|((candidate, _), _)| {
                        candidate.chars().skip(at).take(n).collect::<String>() == *word
                    })
                    .map(|(_, w)| *w)
                    .sum();
                if mass >= 0.2 * total {
                    for (slot, ch) in chars[at..at + n].iter_mut().zip(word.chars()) {
                        *slot = ch;
                    }
                }
                at += n;
            }
            text = chars.iter().collect();
            seq = prefix.clone();
            seq.extend(chars.iter().map(|c| self.tokens[c]));
            self.ensure(&[seq.clone()])?;
        }
        let chars: Vec<_> = text.chars().collect();
        let syllables: Vec<_> = q.pinyin.split_whitespace().collect();
        let nodes: Vec<_> = (prefix.len() + 1..=seq.len())
            .map(|n| self.nodes[&seq[..n]])
            .collect();
        let mut segments = vec![0f32; nodes.len() * 2];
        let mut entities = vec![0f32; nodes.len() * 5];
        let heads_ok = unsafe {
            (self.heads)(
                self.model,
                nodes.as_ptr(),
                nodes.len() as i32,
                1,
                segments.as_mut_ptr(),
            ) != 0
                && (self.heads)(
                    self.model,
                    nodes.as_ptr(),
                    nodes.len() as i32,
                    0,
                    entities.as_mut_ptr(),
                ) != 0
        };
        let mut words: Vec<(String, String)> = Vec::new();
        let mut start = 0;
        for i in 1..=chars.len() {
            let inside_entity =
                i < chars.len() && (entities[i * 5 + 2] >= 0.8 || entities[i * 5 + 4] >= 0.8);
            if i == chars.len() || (heads_ok && segments[i * 2 + 1] >= 0.5 && !inside_entity) {
                words.push((
                    chars[start..i].iter().collect(),
                    syllables[start..i].join(" "),
                ));
                start = i;
            }
        }
        let peak = scores.iter().copied().fold(f32::NEG_INFINITY, f32::max);
        let weights: Vec<_> = scores.iter().map(|s| (*s - peak).exp()).collect();
        let total: f32 = weights.iter().sum();
        let mut uncertain = vec![false; chars.len()];
        let mut at = 0;
        for (word, _) in &words {
            let n = word.chars().count();
            let mass: f32 = all
                .iter()
                .zip(&weights)
                .filter(|((candidate, _), _)| {
                    candidate.chars().skip(at).take(n).collect::<String>() == *word
                })
                .map(|(_, w)| *w)
                .sum();
            if mass < total * 0.075 {
                uncertain[at..at + n].fill(true);
            }
            at += n;
        }
        Ok(Some(Answer {
            key: q.key.clone(),
            text,
            pinyin: q.pinyin.clone(),
            words,
            uncertain,
        }))
    }
}

const MODELS: [&str; 2] = ["nova", "supernova"];

#[derive(serde::Deserialize)]
struct Installed {
    sha256: String,
    bytes: u64,
}

fn file_digest(path: &Path, size: u64) -> Result<String, String> {
    use windows::Win32::Security::Cryptography::{BCryptHash, BCRYPT_SHA256_ALG_HANDLE};
    if std::fs::metadata(path).map_err(|e| e.to_string())?.len() != size
        || size > 1024 * 1024 * 1024
    {
        return Err("模型大小不正确".into());
    }
    let bytes = std::fs::read(path).map_err(|e| e.to_string())?;
    let mut hash = [0u8; 32];
    unsafe { BCryptHash(BCRYPT_SHA256_ALG_HANDLE, None, &bytes, &mut hash).ok() }
        .map_err(|e| e.to_string())?;
    Ok(hash.iter().map(|b| format!("{b:02x}")).collect())
}
fn installed(dir: &Path, i: usize) -> Result<Native, String> {
    let root = dir.join("enhancement");
    let (path, expected, size) = match std::fs::read(root.join(format!("{}.json", MODELS[i]))) {
        Ok(bytes) => {
            let m: Installed = serde_json::from_slice(&bytes).map_err(|e| e.to_string())?;
            if m.sha256.len() != 64 || !m.sha256.bytes().all(|v| v.is_ascii_hexdigit()) {
                return Err("无效模型校验记录".into());
            }
            (
                root.join(MODELS[i]).join(format!("{}.gguf", m.sha256)),
                m.sha256,
                m.bytes,
            )
        }
        Err(e) if e.kind() == std::io::ErrorKind::NotFound && i == 0 => {
            (root.join("nova-v1.gguf"), LEGACY_SHA.to_string(), 116198144)
        }
        Err(e) => return Err(e.to_string()),
    };
    if file_digest(&path, size)? != expected {
        return Err("增强模型校验失败；请重新下载".into());
    }
    validate_kind(Native::load(&path)?, i)
}
fn validate_kind(model: Native, i: usize) -> Result<Native, String> {
    if (i == 1) == model.merges.is_empty() {
        return Err("模型架构或分词器与所选模型不匹配".into());
    }
    Ok(model)
}
/// An isolated process proves a downloaded model can both load and evaluate before activation.
pub fn check_file(kind: &str, path: &Path) -> Result<(), String> {
    let i = MODELS.iter().position(|v| *v == kind).ok_or("未知模型")?;
    let mut m = validate_kind(Native::load(path)?, i)?;
    let ch = *m.tokens.get(&'中').ok_or("模型缺少中文字表")?;
    m.ensure(&[vec![m.bos, ch]])?;
    if !m.score(&[m.bos, ch], 1).is_finite() {
        return Err("推理验证失败".into());
    }
    Ok(())
}

#[derive(Default)]
struct Control {
    enabled: bool,
    generations: [u64; 2],
    statuses: [EnhancementStatus; 2],
    query: Option<Query>,
    /// Key and revision of the query being computed. Its result is kept only
    /// while no newer query has been submitted since it started.
    running: Option<(String, u64)>,
    shutdown: bool,
    answers: VecDeque<Answer>,
}
struct Shared {
    control: Mutex<Control>,
    wake: Condvar,
    latest: AtomicU64,
}
pub struct Worker {
    shared: Arc<Shared>,
}
impl Worker {
    pub fn new(dir: PathBuf) -> Arc<Self> {
        let shared = Arc::new(Shared {
            control: Mutex::new(Control::default()),
            wake: Condvar::new(),
            latest: AtomicU64::new(0),
        });
        let s = shared.clone();
        std::thread::Builder::new()
            .name("freetype-enhancement".into())
            .spawn(move || run_worker(s, dir))
            .expect("enhancement worker");
        Arc::new(Self { shared })
    }
    pub fn enable(&self, on: bool) {
        self.set(0, on);
    }
    pub fn set(&self, i: usize, on: bool) {
        let mut c = self.shared.control.lock().unwrap();
        c.generations[i] = c.generations[i].wrapping_add(1);
        let status = &mut c.statuses[i];
        status.enabled = on;
        status.error.clear();
        status.state = if on { "loading" } else { "stopping" }.into();
        c.enabled = c.statuses.iter().any(|s| s.enabled);
        c.query = None;
        c.answers.clear();
        self.shared.latest.fetch_add(1, Ordering::Relaxed);
        self.shared.wake.notify_one();
    }
    pub fn status(&self) -> EnhancementStatus {
        self.status_for(0)
    }
    pub fn status_for(&self, i: usize) -> EnhancementStatus {
        let mut s = self.shared.control.lock().unwrap().statuses[i].clone();
        if s.state.is_empty() {
            s.state = "off".into();
        }
        s
    }
    pub fn enabled(&self) -> bool {
        self.shared.control.lock().unwrap().enabled
    }
}
impl Drop for Worker {
    fn drop(&mut self) {
        let mut c = self.shared.control.lock().unwrap();
        c.shutdown = true;
        self.shared.latest.fetch_add(1, Ordering::Relaxed);
        self.shared.wake.notify_one();
    }
}
impl Backend for Worker {
    fn available(&self) -> bool {
        let c = self.shared.control.lock().unwrap();
        c.statuses.iter().any(|s| s.enabled && s.state != "error")
    }
    fn submit(&self, q: Query) {
        let mut c = self.shared.control.lock().unwrap();
        if !c.enabled
            || !c.statuses.iter().any(|s| s.enabled && s.state != "error")
            || c.answers.iter().any(|a| a.key == q.key)
            || c.query.as_ref().is_some_and(|v| v.key == q.key)
            || c.running.as_ref().is_some_and(|(key, revision)| {
                *key == q.key && *revision == self.shared.latest.load(Ordering::Relaxed)
            })
        {
            return;
        }
        c.query = Some(q);
        self.shared.latest.fetch_add(1, Ordering::Relaxed);
        self.shared.wake.notify_one();
    }
    fn answer(&self, key: &str) -> Option<Answer> {
        self.shared
            .control
            .lock()
            .unwrap()
            .answers
            .iter()
            .find(|a| a.key == key)
            .cloned()
    }
}
fn guarded_model<T>(run: impl FnOnce() -> Result<T, String>) -> Result<T, String> {
    std::panic::catch_unwind(std::panic::AssertUnwindSafe(run))
        .unwrap_or_else(|_| Err("增强模型计算异常；请重新启用".into()))
}
fn run_worker(s: Arc<Shared>, dir: PathBuf) {
    crate::background_thread();
    let mut models: [Option<Native>; 2] = [None, None];
    let mut generations = [0; 2];
    loop {
        let mut c = s.control.lock().unwrap();
        if c.shutdown {
            return;
        }
        if let Some(i) = (0..2).find(|&i| generations[i] != c.generations[i]) {
            generations[i] = c.generations[i];
            let enabled = c.statuses[i].enabled;
            drop(c);
            models[i] = None;
            let result = enabled.then(|| installed(&dir, i)).transpose();
            c = s.control.lock().unwrap();
            if generations[i] == c.generations[i] {
                match result {
                    Ok(model) => {
                        models[i] = model;
                        c.statuses[i].state = if enabled { "ready" } else { "off" }.into();
                    }
                    Err(e) => {
                        c.statuses[i].state = "error".into();
                        c.statuses[i].error = e;
                    }
                }
            }
            continue;
        }
        if models.iter().any(Option::is_some) {
            if let Some(q) = c.query.take() {
                let revision = s.latest.load(Ordering::Relaxed);
                c.running = Some((q.key.clone(), revision));
                drop(c);
                // Isolate faults by model. Releasing native buffers and inference never hold the input lock.
                let mut faults: [Option<String>; 2] = [None, None];
                let mut proposals: [Option<Answer>; 2] = [None, None];
                for (i, model) in models.iter_mut().enumerate() {
                    if s.latest.load(Ordering::Relaxed) != revision {
                        break;
                    }
                    if let Some(native) = model {
                        match guarded_model(|| native.run(&q, revision, &s.latest)) {
                            Ok(a) => proposals[i] = a,
                            Err(e) => {
                                faults[i] = Some(e);
                                *model = None;
                            }
                        }
                    }
                }
                let [a, b] = proposals;
                let answer = match (a, b) {
                    (Some(a), Some(b))
                        if a.text != b.text && s.latest.load(Ordering::Relaxed) == revision =>
                    {
                        let mut votes = [0.0; 2];
                        for (i, model) in models.iter_mut().enumerate() {
                            if let Some(native) = model {
                                match guarded_model(|| {
                                    native.preference(&q.context, &a.text, &b.text)
                                }) {
                                    Ok(v) => votes[i] = v,
                                    Err(e) => {
                                        faults[i] = Some(e);
                                        *model = None;
                                    }
                                }
                            }
                        }
                        let weight = if q.context.bytes().any(|v| v.is_ascii_alphabetic()) {
                            1.5
                        } else {
                            1.0
                        };
                        if models[0].is_none() {
                            models[1].as_ref().map(|_| b)
                        } else if models[1].is_none() || votes[0] + weight * votes[1] >= 0.0 {
                            Some(a)
                        } else {
                            Some(b)
                        }
                    }
                    (a, b) => a.or(b),
                };
                c = s.control.lock().unwrap();
                c.running = None;
                for (i, error) in faults.into_iter().enumerate() {
                    if let Some(e) = error.filter(|_| generations[i] == c.generations[i]) {
                        c.statuses[i].state = "error".into();
                        c.statuses[i].error = e;
                    }
                }
                if c.enabled && s.latest.load(Ordering::Relaxed) == revision {
                    // A spelling containing only out-of-vocabulary characters
                    // stays with the base result and must not poll forever.
                    let answer = answer.or_else(|| {
                        q.candidates.first().map(|text| Answer {
                            uncertain: Vec::new(),
                            key: q.key.clone(),
                            text: text.clone(),
                            pinyin: q.pinyin.clone(),
                            words: vec![(text.clone(), q.pinyin.clone())],
                        })
                    });
                    if let Some(a) = answer {
                        c.answers.push_back(a);
                        while c.answers.len() > 8 {
                            c.answers.pop_front();
                        }
                    }
                }
                continue;
            }
        }
        c = s.wake.wait(c).unwrap();
        drop(c);
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn actual_model_generates_and_scores_constrained_sentence() {
        let Some(path) = std::env::var_os("FREETYPE_TEST_NOVA") else {
            return;
        };
        let mut native = Native::load(Path::new(&path)).unwrap();
        let q = Query {
            key: "test".into(),
            context: String::new(),
            pinyin: "zhe ge jie kou fan hui tai man le".into(),
            candidates: vec!["这个借口返回太慢了".into()],
            letters: [
                "这者",
                "个各",
                "借接姐",
                "口扣",
                "返反",
                "回会",
                "太台",
                "慢满",
                "了乐",
            ]
            .iter()
            .map(|s| s.chars().collect())
            .collect(),
            variants: Vec::new(),
            blocks: Vec::new(),
        };
        let result = native.run(&q, 1, &AtomicU64::new(1)).unwrap().unwrap();
        assert_eq!(result.text, "这个接口返回太慢了");
        assert_eq!(
            result
                .words
                .iter()
                .map(|(w, _)| w.as_str())
                .collect::<String>(),
            result.text
        );
    }
    fn query(pinyin: &str, letters: &[&str], candidates: &[&str]) -> Query {
        Query {
            key: "test".into(),
            context: String::new(),
            pinyin: pinyin.into(),
            candidates: candidates.iter().map(|s| s.to_string()).collect(),
            letters: letters.iter().map(|s| s.chars().collect()).collect(),
            variants: Vec::new(),
            blocks: Vec::new(),
        }
    }
    /// 词库候选的字数可以与音节数不同（如带间隔号的人名）；这类候选无法逐字对齐读音，
    /// 不能参与模型结果，否则切分读音时越界会让增强线程退出。
    #[test]
    fn actual_model_skips_candidates_that_cannot_align_with_syllables() {
        let Some(path) = std::env::var_os("FREETYPE_TEST_NOVA") else {
            return;
        };
        let mut native = Native::load(Path::new(&path)).unwrap();
        let q = query("ma ke tu wen", &["吗", "可", "土", "问"], &["马克·吐温"]);
        let result = native.run(&q, 1, &AtomicU64::new(1)).unwrap().unwrap();
        assert_eq!(result.text.chars().count(), 4);
        assert_eq!(
            result
                .words
                .iter()
                .map(|(_, p)| p.split_whitespace().count())
                .sum::<usize>(),
            4
        );
    }
    /// 长句的束搜索与词库候选必须一起放进固定的模型缓存；容量不足是单次查询的
    /// 限制，不能把增强模型置为错误状态。
    #[test]
    fn actual_model_keeps_long_queries_within_cache_capacity() {
        let Some(path) = std::env::var_os("FREETYPE_TEST_NOVA") else {
            return;
        };
        let mut native = Native::load(Path::new(&path)).unwrap();
        let pool: Vec<char> = "的一是在不了有和人这中大为上个国我以要他时来用们生到作地于出就分对成会可主发年动同工也能下过子说产种面而方后多定行学法所民得经十三之进着等部度家电力里如水化高自二理起小物现实加量都两体制机当使点从业本去把性好应开它合还因由其些然前外天政四日那社义事平形相全表间样与关各重新线内数正心反你明看原又么利比或但质气第向道命此变条只没结解问意建月公无系军很情者最立代想已通并提直题党程展五果料象员革位入常文总次品式活设及管特件长求老头基资边流路级少图山统接知较将组见计别她手角期根论运农指几九区强放决西被干做必战先回则任取据处府王队".chars().collect();
        let letters: Vec<String> = (0..96)
            .map(|i| pool[i * 3 % pool.len()..].iter().take(24).collect())
            .collect();
        let letters: Vec<&str> = letters.iter().map(String::as_str).collect();
        let pinyin = vec!["de"; 96].join(" ");
        let candidates: Vec<String> = (0..8)
            .map(|k| {
                (0..96)
                    .map(|i| pool[(i * 7 + k * 31) % pool.len()])
                    .collect()
            })
            .collect();
        let candidates: Vec<&str> = candidates.iter().map(String::as_str).collect();
        let q = query(&pinyin, &letters, &candidates);
        for _ in 0..3 {
            let result = native.run(&q, 1, &AtomicU64::new(1)).unwrap().unwrap();
            assert_eq!(result.text.chars().count(), 96);
        }
    }
    /// 输入一个键再退格会重新提交正在计算的查询；中间那次提交已让本轮计算作废，
    /// 所以必须重新排队，否则当前输入永远拿不到结果，候选窗也会一直轮询。
    #[test]
    fn actual_worker_answers_query_resubmitted_after_a_newer_one() {
        let Some(path) = std::env::var_os("FREETYPE_TEST_NOVA") else {
            return;
        };
        let dir = Path::new(env!("CARGO_MANIFEST_DIR"))
            .join("../../_temp/enhancement-tests")
            .join(format!("freetype-worker-{}", std::process::id()));
        std::fs::create_dir_all(dir.join("enhancement")).unwrap();
        let model = dir.join("enhancement/nova-v1.gguf");
        if !model.exists() {
            std::fs::hard_link(&path, &model)
                .or_else(|_| std::fs::copy(&path, &model).map(|_| ()))
                .unwrap();
        }
        let worker = Worker::new(dir.clone());
        worker.enable(true);
        let wait = |done: &dyn Fn() -> bool| {
            let start = std::time::Instant::now();
            while !done() {
                assert!(
                    start.elapsed() < std::time::Duration::from_secs(120),
                    "{:?}",
                    worker.status()
                );
                std::thread::sleep(std::time::Duration::from_millis(5));
            }
        };
        wait(&|| worker.status().state == "ready");
        let pool = "这个接口返回太慢了我们需要重新设计一下缓存策略然后再测试";
        let long = |key: &str| {
            let mut q = query(&vec!["de"; 24].join(" "), &vec![pool; 24], &[]);
            q.key = key.into();
            q
        };
        worker.submit(long("current"));
        wait(&|| worker.shared.control.lock().unwrap().running.is_some());
        worker.submit(long("typed"));
        worker.submit(long("current"));
        wait(&|| worker.answer("current").is_some());
        drop(worker);
        let _ = std::fs::remove_dir_all(&dir);
    }
    #[test]
    fn actual_dictionary_supplies_model_generation_candidates() {
        let Some(path) = std::env::var_os("FREETYPE_TEST_NOVA") else {
            return;
        };
        let Some(resources) = std::env::var_os("FREETYPE_TEST_REAL_RESOURCES") else {
            return;
        };
        let directory = Path::new(env!("CARGO_MANIFEST_DIR"))
            .join("../../_temp/enhancement-tests")
            .join(format!("freetype-model-real-{}", std::process::id()));
        std::fs::create_dir_all(&directory).unwrap();
        let e = crate::host::load_engine(Path::new(&resources), &directory, "")
            .unwrap()
            .engine;
        struct Idle;
        impl Backend for Idle {
            fn submit(&self, _: Query) {}
            fn answer(&self, _: &str) -> Option<Answer> {
                None
            }
        }
        e.set_enhancement(Some(Arc::new(Idle)));
        let choices = e.input("zhegejiekoufanhuitaimanle");
        let top = &choices[0];
        let q = e
            .enhancement_query(
                "zhegejiekoufanhuitaimanle",
                &top.pinyin,
                choices
                    .iter()
                    .filter(|c| c.pinyin == top.pinyin)
                    .map(|c| c.text.clone())
                    .collect(),
            )
            .unwrap();
        let mut native = Native::load(Path::new(&path)).unwrap();
        let result = native.run(&q, 1, &AtomicU64::new(1)).unwrap().unwrap();
        assert_eq!(result.text, "这个接口返回太慢了", "pinyin={}", q.pinyin);
    }
}
