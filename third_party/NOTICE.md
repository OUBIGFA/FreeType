# FreeType 第三方声明

本文件随安装器安装为 `THIRD-PARTY-NOTICES.txt`。完整许可原文位于安装目录的 `third-party/`；默认词库的原有声明也保留在 `data/`。完整来源与对应源码独立保存在本地同版本 `FreeType-<版本>-Sources.tar.xz`，不占用安装器空间，也不上传为发布附件。准确本地文件名、SHA-256 和公开源码仓库见 `third-party/SOURCES.txt`。GPL、MPL 等组件的对应源码义务不因拆包而取消；公开分发前须核对固定修订源码、必要修改及生成脚本的获取方式，并在下载页给出明确说明。

**程序、词库、模型和图标保留各自的许可，不将 FreeType 整包改称为一种许可证。** 本次核对以固定修订和随包材料为边界；不包含未打包的模型、私人词库或上游其他平台组件。

## 1. 如何核对本包

候选诊断的会话事件和评测转换约定改写自 WowType contributors 的修订 `af506728714377b6c416045dc5baf06fadeb8014`，按 Apache-2.0 分发。FreeType 在 `core/src/session_trace.rs` 标明修改，增加有界内存记录，并由 Windows 服务后台写入、导出和清空；未采用上游输入线程同步写文件的方式。固定授权证据保存在仓库 `third_party/licenses/WowType-DIAGNOSTICS-README.txt`，修改后的源码进入同版本本地来源包。

- `third-party/manifest.json` 列出本次构建的组件、版本、随包许可文件、独立来源包内的源码路径、逐文件 SHA-256 和已知未解决项。
- Rust 范围为 x64 服务及 x64/x86 输入法 DLL 的普通依赖图；不把仅用于构建或测试的依赖宣称为随包运行时。
- Go 范围为 Windows 应用实际导入的外部模块，以及 Go 标准库和标准库内附的依赖声明。
- 一个模块的原始声明可能涉及该模块其他平台或附属部分。保留这些原文不表示其中每一段代码都被链接进 Windows 程序；清单不是逐符号链接分析。
- 项目不改写上游许可正文。模块的源码下载包、Rust/Go 版本和数据来源均与构建输入对应。具体义务以上游许可原文为准，不以本摘要代替。
- 本地 `build-info.json` 记录声明清单摘要、五个 Windows 文件的版本资源和实际构建来源；它不作为公开安装包的附件。

## 2. 引擎与应用依赖

### 水杉符号词库与查询

符号名称表逐字节复用 [msime-dictionary](https://github.com/metasequoiaime/msime-dictionary/blob/864af0c905534cedc4643e21c9f7f69c085d0499/sources/symbols/symbol-names.tsv)，固定修订 `864af0c905534cedc4643e21c9f7f69c085d0499`；文件头明确以 MPL-2.0 发布。查询模块改编自 [msime](https://github.com/metasequoiaime/msime/blob/e0953abd4501c293eaffcbbf63dce598951308c4/crates/engine/src/local/symbol_candidates.rs) 的同名模块，固定修订 `e0953abd4501c293eaffcbbf63dce598951308c4`，MPL-2.0，Metasequoia IME contributors。FreeType 适配双拼解码、候选位置及通用名称后缀；完整原表不改动。`core/src/symbol_candidates.rs` 和 `core/data/symbol-names.tsv` 保留该许可及修改声明，对应源码随本地 Sources 归档保留，也可按本包构建修订从 FreeType 公开仓库获取。

日期模板解析使用 Chrono 0.4.45，MIT 或 Apache-2.0；不附带时区数据库。

### 独立英文词典与拆字查询数据

英文词条、短语、音标及中文释义取自 [ECDICT](https://github.com/skywind3000/ECDICT)，固定修订 `39cfb9672c0906b63569e0453c2e6abfb9ab182a`，MIT，Copyright (c) 2025 Linwei。FreeType 过滤词缀及非字母表达、规整查询编码，并生成只读索引；未复制水杉的英文实现。

拆字数据取自 [rime-radical-pinyin](https://github.com/mirtlecn/rime-radical-pinyin)，固定修订 `87e73d7182916f3db9dbc0b6a4d18a78a775b298`，GPL-3.0，©2026 Mirtle。上游同时声明聚合了 chaizi（CC-BY-3.0）、CHISE ids（GPL-2.0-or-later）和 yi-bai/ids（MIT）；独立来源包保留完整上游源码归档及其中的署名，安装器保留许可与署名。转换后的拆字索引作为独立数据按 GPL-3.0 分发，不把其许可改成程序的 Apache-2.0。

规范读音取自 [pinyin-data](https://github.com/mozillazg/pinyin-data)，固定修订 `fe29ad32bdf352b31a02b9936e537f575432e9a6`，MIT，Copyright (c) 2016 mozillazg。第二读音优先使用现代词典共同收录的数据，缺少读音时留空；原始数据说明与署名一起保留。

来源和 SHA-256 见 `third_party/manifests/input-tools.json`。安装包的 `third-party/data/` 包含各自许可证；原始输入及 FreeType 转换脚本放入同版本独立来源包；完整生成输入留在可下载的固定修订，不以少量演示词表替代。查询与拼写建议在本地执行。

### WowType

来源：`https://github.com/Gloridust/WowType`，固定修订 `5656e136e9f5fc32837c87bc1a2242ec159a32d7`。

FreeType 复用其 Rust 引擎、C ABI 和行为测试，并增加 Windows 服务、TSF 输入法和设置程序。原有内部 crate 名与 `wowtype_` ABI 前缀为保持上游兼容而保留。

2026-11-14 复核固定修订的 README，原文明确“代码按 MIT 或 Apache-2.0 双许可证发布，任选其一。”同修订 `core/Cargo.toml` 声明 `MIT OR Apache-2.0`。根目录没有 LICENSE 文件，不等于缺少公开授权。

本次分发选择上游允许的 Apache-2.0 选项。`third-party/engine/wowtype-core@<修订>/` 提供标准许可全文、上游完整 README 和 Cargo 声明；来源、Git blob 和 SHA-256 见源码仓库的 `third_party/manifests/authorization.json`。保留原有双许可声明，不代上游编造版权人或授权年份。

本次 Windows 构建所用的已修改上游引擎与转换源码带有明确修改标识，具体差异可与该固定修订比较。原有署名、许可及归属声明保留；Apache-2.0 不授予上游商标权。默认词库、模型、OpenCC 和 Unicode 数据的独立许可不由这项代码授权代替。

输入统计另外直接移植 WowType 修订 `bb2a04fd573f1e5f2444ee68f8f71b7ea429b3c5` 的 `settings/wowtype-config`：指标计算、六项概览、六行实体键盘、相对热度、趋势、类型与候选分类页面。FreeType 改用 Go/mygo 原生控件和图表、Windows 扫描码及现有日统计数据；保留今日时段、年度记录和明细，不展示尚未采集的模式与方案分布。该修订同样提供 MIT 或 Apache-2.0，选择 Apache-2.0；`third-party/ui/wowtype-keyboard@<修订>/` 保留许可全文、原始 README 和修改声明；未修改源码节选放入独立来源包。

2026-12-18 另外择要移植 WowType `pre-release` 修订 `5e9eb28f0a1129503b1f97c4e7f5dbf5e9798c7b` 的核心排序、多音字读音隔离学习、简拼尾声母与元音首字、大写英文排序、小鹤 `ng`、数字标点退格重打、WTNN v2 半精度 NNLM 与查询缓存改进（`MIT OR Apache-2.0`，选择 Apache-2.0），并保留 FreeType 既有输入边界与文件校验；其余 Windows 交互项（WebDAV `MKCOL` 409 探测、TSF 无界面候选竞态修复、左右 Shift/Ctrl 选词、卸载默认保留数据、失焦清除未选词拼音、词库多选导入、候选字号上限 72 与首候选颜色）均独立实现，未复制任何 GPL-3.0 代码或数据。

### Rust 与 Go 模块

- Rust 包由 `Cargo.lock` 固定；许可原文位于 `third-party/rust/<包名>@<版本>/`。包含 `windows` 系列绑定、Serde 和 Unicode 相关组件等。MIT、Apache、Unicode 等声明分别保留，不统一改写成一种许可。
- mygo 固定为 `v1.0.0-beta.17.0.20261228144302-028a9f13ef2a`，来源 `https://github.com/egoist/mygo/tree/028a9f13ef2af092e9afa787b9800d27e7b4d7d3`，采用 MIT 许可。使用上游原始模块，托盘菜单沿用 mygo 默认样式与尺寸。应用和运行时的许可及附属声明位于 `third-party/go/github.com/egoist/mygo@v1.0.0-beta.17.0.20261228144302-028a9f13ef2a/`。
- 更新功能使用 `github.com/creativeprojects/go-selfupdate v1.7.1`。它和其余实际导入的 Go 模块按 `windows/app/go.mod`、`go.sum` 固定，原文位于 `third-party/go/<模块>@<版本>/`，完整列表见随包清单。
- `github.com/hashicorp/go-cleanhttp v0.5.2`、`go-retryablehttp v0.7.8`、`go-version v1.9.0` 使用 MPL-2.0。FreeType 未修改这些模块；本地来源归档的对应模块 `source/` 目录保留原始 Go 模块 zip；模块的固定版本和公开来源见随包清单。修改这些模块时必须同步更新对应源码及声明。
- Go 运行时使用 Go `1.27.4`，保留 BSD 许可、PATENTS 和标准库内附依赖声明，见 `third-party/toolchain/go@go1.27.4/`。
- Rust 标准库声明保留在 `third-party/toolchain/rust@<实际版本>/COPYRIGHT-library.html`，版本由构建时的工具链确定。它不表示 FreeType 分发了整个 Rust 编译器。

### FreeFolio 控件绑定

设置窗口与宠物采用 [FreeFolio 控件绑定](https://github.com/OUBIGFA/FreeFolio/tree/ef34797bf2d40f43a2ffdd377dfbf0595c0e8ce4/internal/chrome/ui) 的部分代码。FreeType 为输入控件、弹窗、统计图、主题和动画调度调整了实现。MIT 许可及原署名见 `third-party/ui/FreeFolio@ef34797bf2d40f43a2ffdd377dfbf0595c0e8ce4/FreeFolio-LICENSE.txt`。

## 3. 默认数据与图标

- 白霜主库来自 `gaboolic/rime-frost` 修订 `555a736932de245d7f59f640a98bd58f368792b3`，采用 GPL-3.0。其上游词表来源需与固定输入一并核对。
- 万象补充来自 `amzxyz/rime-wanxiang-data` 修订 `4b50697bc3fa45ea7f79faebcc731fb42a3b6d8c`。作者为 amzxyz，其原创字词数据采用 CC BY 4.0；此范围不覆盖其程序代码及第三方组件。只合入字表、基础词、兼容读音、地名、名人和艺人六张核心表，不复制万象程序或 `.gram` 模型。
- 数据转换包括去除拼音声调、将 ü 转为 v、按引擎量级归一化词频、白霜优先去重、万象补缺、已有两字及以上词融合语料词频、合入项目热词，以及按过滤词表整词移除错条目。原始来源、转换输入摘要和改动说明见 `data/SOURCE.txt`、`data/MANIFEST.json`；生成脚本及固定输入配置位于 FreeType 源码仓库的 `tools/make_default_data.py` 和 `third_party/manifests/default-data.json`。
- 语料词频 `data/tatoeba-freq.tsv` 来自 `https://tatoeba.org` 2026-11-05 导出的中文句子 `cmn_sentences.tsv.bz2`，采用 CC BY 2.0 FR（`https://creativecommons.org/licenses/by/2.0/fr/`），署名为 Tatoeba contributors（各句作者见 `tatoeba.org` 对应句子页面）。该表原样取自 WowType 修订 `d145a93`（词频统计脚本保留在 `tools/mine_corpus_freq.py`，其头注提及的封装入口 `scripts/make-tatoeba-freq.sh` 位于该上游修订，FreeType 默认不重新生成）。仓库与安装包仅包含统计词频及按权重 `0.3` 融合到默认词库已有词后的结果，不含原始句子；具体参数与过滤词说明保留在 `data/SOURCE.txt` 和 `third-party/data/default@<数据版本>/`。
- 独立来源包的 `data/default@<数据版本>/source/default-data-sources.zip` 提供实际参与生成的原始词表、完整头部声明、GPL 和万象许可范围、热词、过滤词、语料词频、固定配置及转换工具。解压后按其中的 `README.txt` 重建，无须重新下载上游词库归档。白霜及其派生词表的分发保留 GPL-3.0 条件；万象原始数据的 CC BY 4.0 署名和范围及 Tatoeba 的 CC BY 2.0 FR 署名仍须保留。
- 整句增强模型 `nnlm.bin` 来自 WowType contributors 的 `nnlm-2026.11.17` 发布，按 CC BY-SA 4.0 原样分发。模型版本、校验值、下载地址及 LCCC、中文维基百科的训练数据署名见安装目录 `data/neural-model.json`；许可全文见 `data/LICENSE`。

- 词级语言模型 `words.lm` 来自 WowType 的 `lm-2026.11.09` 数据发布，采用 CC BY-SA 4.0，署名为 WowType contributors。本包未修改模型内容，SHA-256 为 `42cb7c4a7cededa29b1a9ff105530085529fefff96535cc051341ebd51605dbe`。训练语料署名包括 LCCC（thu-coai，MIT）和中文维基百科（CC BY-SA 4.0）；发布说明和许可全文位于 `third-party/model/word-lm@lm-2026.11.09/`。再次分发须保留署名、许可及改动说明；改编模型时遵守相同方式共享条件，不将其套用为程序代码许可。
- GPL-3.0、CC BY 4.0、CC BY-SA 4.0 原文在 `data/LICENSE`；万象的原始许可范围和第三方声明在 `data/WANXIANG-LICENSE-SCOPE.md`、`data/WANXIANG-NOTICE.md`。`third-party/data/default@<数据版本>/` 另保留这些声明。词库和模型以独立数据文件分发。保留 GPL 派生词表的义务，不将独立程序与未修改模型混称为同一衍生作品，也不能因同包分发而省略任一来源的义务。
- `data/s2t.tsv` 是 OpenCC `1.4.1` 的字符与词组级简繁映射，不含 OpenCC 程序。本包保留映射内容；转换脚本为 `tools/opencc2tsv.py`。OpenCC 项目为 `https://github.com/BYVoid/OpenCC`，采用 Apache-2.0；完整许可和作者名单在 `third-party/data/opencc@1.4.1/`，运行数据保留在 `data/s2t.tsv`；对应来源副本在独立来源包的 `source/` 内提供。
- 关于页的 GitHub 标志来自 `primer/octicons` 修订 `68ec2de8d0ddfcbb7497da01d0b7d98eb5593020`，采用 MIT 许可。FreeType 只调整 SVG 填充以跟随文字颜色，许可原文在 `third-party/asset/octicons@<修订>/`。
- 设置窗口的侧边栏、状态与候选窗固定排位角标图标来自 `saoudi-h/solar-icons` 修订 `ab241e1bf578dcfe45b0197aee59bd9a08b5fe68` 的 Linear 风格 SVG。图标设计为 Solar Icons Set，作者 480 Design（`https://www.figma.com/community/file/1166831539721848736`），采用 CC BY 4.0（`https://creativecommons.org/licenses/by/4.0/`）；打包项目由 Hakim Saoudi 以 MIT 许可发布。FreeType 未修改图形，显示时按界面文字或底色对比度着色。许可原文在 `third-party/asset/solar-icons@<修订>/`。

- 编入引擎的 emoji 关键词来自 WowType 的 `core/src/emoji/cldr.tsv`，使用 Unicode emoji-test.txt 18.0 和 CLDR 中英文数据，按原脚本筛选 emoji 15.0 及以前条目。原文件声明 `Copyright © 1991-2026 Unicode, Inc.`，适用 Unicode License v3；许可位于 `third-party/data/unicode-cldr@wowtype-5656e136/`，带原始头部的数据放入独立来源包。许可镜像还提及 LDML 规范文档；本包使用的是数据，不分发该规范文档，不能把数据许可扩张为规范文档许可。

## 4. NSIS 安装器

mygo 使用 NSIS `3.13` 及 Modern UI 生成安装器，并使用 LZMA 压缩。来源为 `https://nsis.sourceforge.io/`。

NSIS `COPYING` 区分通用代码的 zlib/libpng 许可、bzip2 压缩模块的 bzip2 许可，以及 LZMA 压缩模块的 CPL-1.0。原文还包含 LZMA 的链接例外；不能把所有部分统一写成 zlib，也不能把该例外当成免除对 LZMA 自身修改的义务。

`third-party/installer/nsis@3.13/` 保留 `COPYING` 和 Modern UI 许可；独立来源包的对应目录保留 `source/nsis-3.13-src.tar.bz2` 对应源码。FreeType 未修改 NSIS 源码；安装器行为由项目的 `windows/app/installer.nsh` 与 mygo 模板生成。源码归档摘要是项目固定输入，不是发布方数字签名。构建会检查实际 NSIS 版本与所附源码版本相同。

## 5. 更新这份声明

### 词库格式转换

设置程序通过独立命令行进程调用未修改的深蓝词库转换 v3.7.0，源码固定为 `studyzy/imewlconverter@7ffec25f56a0a57ed9a9d180c116703daba8efba`，发布方采用 GPL-3.0。软件随附独立的 .NET 10.0.7 运行时，不要求用户安装 .NET；转换只处理本地文件，不启用联网词频生成。格式列表来自该固定引擎实际提供的能力，目标输入法的版本与导入入口仍须匹配。

安装目录 `third-party/tool/dictionary-converter@3.7.0/` 保留转换器、.NET、System.CommandLine、SharpZipLib、UTF.Unknown、ZstdSharp 及 Microsoft.Extensions.DependencyInjection 的许可与声明。UTF.Unknown 的 MPL-1.1/GPL-2.0/LGPL-2.1 原文及固定修订源码均保留。来源包包含转换器原始源码、这些独立依赖的固定源码及精确依赖包；未修改的 .NET 运行时来源为 `https://github.com/dotnet/runtime/tree/v10.0.7`。完整下载地址、版本和摘要见 `third_party/manifests/dictionary-converter.json`，准备入口为 `tools/prepare_dictionary_converter.py`。

升级依赖、替换图标、改动词库或修改上游代码后，重新运行统一构建入口。构建从锁定依赖提取原文；缺许可文件、缺 MPL 对应源码、数据修订不匹配或摘要不符时停止，不能复用另一份安装器的声明。

项目来源登记为 `https://github.com/OUBIGFA/FreeType/tree/main/third_party`。公开发布前核对本次包的许可清单没有未解决项，并核对固定修订源码链接、必要修改及生成脚本的取得方式；本地来源归档不上传。来源包还包含该构建源码树的 `project/FreeType-source.tar`，用于核对转换脚本和预编译索引生成代码；安装器与来源包的配对记录在 `build-info.json`。


### 可选增强模型运行库

FreeType 的 GPT-2 CPU 计算图基于 ggml v1.1.1 的 MIT 示例 `examples/gpt-2/main-backend.cpp`，固定修订 `bb877c0c51f38c52ee2d5e41d58e3d0c20f3fed4`。FreeType 增加 GGUF 读取、树形注意力掩码、辅助头计算和有界接口；修改文件为 `windows/enhancement/gpt2.cpp`。原许可保存在 `third_party/licenses/ggml-LICENSE.txt`，原始源码归档和校验见 `enhancement-runtime.json`，随本地同版本来源包保留。

Nova 模型是用户主动从发布方下载的独立可选数据，不随 FreeType 安装器或来源包分发。发布方声明 GPL-3.0；模型修订、地址和摘要见 `optional-enhancement.json`。本项目没有复制 Nova GPL 程序源码到输入引擎。额外训练语料不公开，不能据此宣称训练过程完全可复现。任何未来重新分发模型的行为仍须独立核对来源及适用义务。

FreeType 在已有 MIT 授权的 ggml 适配器中实现了 Llama 的分组查询注意力、旋转位置编码和混合分词，并使用同一候选融合接口。Nova 和 Supernova 权重由用户从各自仓库的正式版主动下载。模型来源与发布者声明的许可见 `third_party/manifests/optional-enhancement.json`。Supernova 权重采用 CC BY-NC 4.0，并受发布者 [NOTICE](https://github.com/Ben-Daming/supernova-model/blob/main/NOTICE) 中的上游使用条款约束。

### 设置界面字体

- [Google Sans](https://github.com/googlefonts/googlesans) 14.000，Copyright 2025 The Google Sans Project Authors。保留拉丁字母和常用标点，排除 ASCII 数字；SemiBold 子集补齐上游静态文件缺失的 `STAT` 字重 600 轴值。
- [Google Sans Code](https://github.com/googlefonts/googlesans-code) 7.001，Copyright 2026 The Google Sans Code Project Authors。只保留 ASCII 数字 0–9。
- [Noto Sans SC](https://github.com/notofonts/noto-cjk) 2.004，Copyright 2014-2021 Adobe，保留名称 Source。保留 GB2312 汉字、界面补充用字和中日韩标点、全角与半角符号。
- 使用 fontTools 从三套字体的 Regular、Medium、SemiBold 静态直立款式提取子集。字体以私有别名嵌入应用。三者均采用 SIL Open Font License 1.1，原文随安装包放在 `third-party/asset/GoogleSans@14.000/`、`third-party/asset/GoogleSansCode@7.001/` 和 `third-party/asset/NotoSansSC@2.004/`。

### 吉祥物（7paws）

FreeType 的可选「吉祥物」模块（默认关闭）移植 [7paws](https://github.com/7wdn/7paws) v0.6.0（固定修订 `459fdb11000a060b0adc430065737555f91ba139`，MIT 许可）的三维形状、动作、键盘布局和配色。运行时改为 Go 与 mygo 原生绘制、音频和提醒；呼噜音频原样保留。布局与配色由 `tools/prepare_mascot_native.py` 从校验后的上游源码提取。修改与功能映射见 `docs/MASCOT.md`，完整许可随包位于 `third-party/asset/7paws@459fdb11000a060b0adc430065737555f91ba139/7paws-LICENSE.txt`。已移除 Three.js 运行库。mygo 音频使用的 `github.com/tphakala/go-mp3 v0.4.0` 和 `github.com/tphakala/simd v1.16.0` 采用 MIT 许可，许可由 Go 依赖清单收集。

### 笔画筛选码表（rime-stroke）

候选窗上屏前笔画筛选使用的五笔画码表 `core/data/stroke.dict.yaml` 原样取自 [rime/rime-stroke](https://github.com/rime/rime-stroke) 固定修订 `1e8fff9b9494ddec23b0cbc526bcfd8171a6fd48`，采用 LGPL-3.0 许可。构建时由 `core/build.rs` 生成只读笔画查询索引编入引擎。完整许可原文随包位于 `third-party/data/rime-stroke@1e8fff9b9494ddec23b0cbc526bcfd8171a6fd48/rime-stroke-LICENSE.txt`，原始码表与生成脚本保留在同版本独立来源包。

### 可选离线语音输入（sherpa-onnx）

FreeType 的可选离线语音功能默认关闭。独立语音子进程通过 `windows/server/src/voice/ffi/` 中的 Apache-2.0 C ABI 布局动态加载 [k2-fsa/sherpa-onnx](https://github.com/k2-fsa/sherpa-onnx) `v1.13.8`（固定修订 `11afbd009a7f8c08f4bcf2fc1b265d0df4670fbf`）运行库。运行库 DLL、Silero VAD 与各离线语音模型（含 Apache-2.0 许可的 Qwen3-ASR 0.6B）均由用户在设置中按需下载或从本地文件导入，不随 FreeType 安装器或来源包分发；各模型来源、校验值与发布方许可在 `windows/app/voice_models.json` 中逐项标明。

### 可选语音 AI 润色、翻译与选区改写（async-openai / voltip v0.0.20 / Handy / Mozc / uiautomation）

FreeType 的可选语音 AI 润色、翻译与选区改写功能默认关闭（默认完全离线，不含内置密钥）。HTTP 与 OpenAI 兼容协议使用 Rust 社区依赖 `async-openai` 0.43.0 / `async-openai-macros` 0.3.0（MIT，随仓库根许可固定留存）与 `reqwest` 0.13（MIT OR Apache-2.0），其传递依赖 `eventsource-stream` 0.2.3 在上游 `Cargo.toml` 与 `README.md` 声明 `MIT OR Apache-2.0` 但未放独立 `LICENSE` 文件，本次分发选用 Apache-2.0 并随包附带 SPDX Apache-2.0 全文与上游声明文件；语音预设、防提示词注入输出契约、选区 nonce 隔离与答案清洗复用 [sunerpy/voltip](https://github.com/sunerpy/voltip) 最后 Apache-2.0 版本 `v0.0.20`（固定修订 `25f3006a661c2cfd22ade80588e411292a4073db`，Apache-2.0）；推理模型自动降速与按端点 4xx 拒绝回退缓存参考复用 [cjpais/Handy](https://github.com/cjpais/Handy)（固定修订 `da0efb5e43273ce8bd5901362079726b9843d62d`，MIT）。TSF/IMM32 选区读取与原地替换复用 [google/mozc](https://github.com/google/mozc)（固定修订 `849994351a2f420191d147ae61ddd97b573c6c0b`，BSD-3-Clause）方案，非 TSF 宿主兜底读取使用 Rust 依赖 `uiautomation` 0.25.3 / `uiautomation_derive` 0.7.11（Apache-2.0，随仓库根许可固定留存）。
