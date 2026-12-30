# 第三方来源与许可

FreeType 自有代码使用 [MIT 许可证](../LICENSE)。第三方代码、数据、模型和资源保留各自的许可。历史版本的许可不变。

机器可读记录见 [upstreams.json](manifests/upstreams.json)，仓库检查器会核对其中的修订号和 WowType 归档摘要。
默认词库与语言模型的固定输入见 [default-data.json](manifests/default-data.json)。数据生成和打包会核对归档、转换输入及输出摘要。
符号名称词库及查询适配的固定来源见 [symbols.json](manifests/symbols.json)：水杉名称表逐字节复用，查询文件保留 MPL-2.0 并注明 FreeType 改动；完整源码、许可和署名随对应来源包保留。日期模板解析复用 Chrono 0.4.45（MIT 或 Apache-2.0），日期排序参考水杉按稳定格式标识记忆的做法。

随包总声明见 [NOTICE.md](NOTICE.md)。统一构建入口将它安装为 `THIRD-PARTY-NOTICES.txt`，并从实际 Rust/Go 依赖归集许可原文到 `third-party/`，将完整来源和必要源码单独写入仅供本地重建的 `FreeType-<版本>-Sources.tar.xz`，不上传此归档；安装目录 `third-party/SOURCES.txt` 记录来源包的准确文件名、摘要及获取位置。生成清单记录组件版本和逐文件 SHA-256，不入库；固定许可文本和 NSIS 源码输入见 [notice-inputs.json](manifests/notice-inputs.json)。

| 来源 | 固定修订 | 用途 | 许可状态 |
| --- | --- | --- | --- |
| WowType | `5656e136e9f5fc32837c87bc1a2242ec159a32d7` | 保留历史；Rust 引擎、C ABI 和行为测试 | README 明确 MIT 或 Apache-2.0 任选；本次选择 MIT，原文和依据见 [authorization.json](manifests/authorization.json) |
| WowType 字级模型推理 | `a757e8f4ac0cd07908de5692e7d489353db1c4a4` | WTNN 解码与推理，模型另行授权 | MIT 或 Apache-2.0，选择 MIT |
| WowType 输入统计 | `bb2a04fd573f1e5f2444ee68f8f71b7ea429b3c5` | 直接移植指标计算、概览、六行键盘、趋势、类型和候选分类页面；适配 mygo 与现有 Windows 数据 | MIT；安装器保留许可和修改声明，来源包保留原始 README 和源码节选 |
| WowType 候选诊断 | `af506728714377b6c416045dc5baf06fadeb8014` | 改写会话事件、选词记录和评测转换约定；后台持久化及 Windows 设置独立适配 | MIT；固定 README 证据见 `licenses/WowType-DIAGNOSTICS-README.txt`，修改见 `core/src/session_trace.rs` |
| WowType 排序与 NNLM 增量移植 | `5e9eb28f0a1129503b1f97c4e7f5dbf5e9798c7b` | 择要移植多音字按读音学习、简拼尾声母与元音首字、长句排序、大写英文排序、小鹤 `ng`、数字标点退格重打、WTNN v2 半精度 NNLM 与查询缓存，保留 FreeType 边界校验 | MIT 或 Apache-2.0，选择 MIT；修改见 `core/src/` 各文件头声明 |
| mygo | `v1.0.0-beta.19.0.20261230030745-48719f141990`（`48719f141990e29ebfd60d0c2a7cae3fad428295`） | Windows 托盘、设置窗口和安装器 | MIT |
| FreeFolio 控件绑定 | [`ef34797bf2d4`](https://github.com/OUBIGFA/FreeFolio/tree/ef34797bf2d40f43a2ffdd377dfbf0595c0e8ce4/internal/chrome/ui) | 按 FreeType 需要裁剪，适配输入、弹窗、图表、主题和帧调度 | MIT |
| msime-windows | `26796f3ed646e2ce75ba39bca6f1352caca9fd67` | 参照词库、快捷短语批量文件格式，单按 Shift、成对标点后挪光标的处理思路，以及 v0.14.0 公开文档中数据同步的远端布局与合并规则（独立实现）；本地对照副本在 `.local/references/msime-windows`（不入库） | GPL-3.0；未复制代码或数据 |
| rime-frost（白霜） | `555a736932de245d7f59f640a98bd58f368792b3` | 默认中文主库、细胞词库、字表与英文词表；由雾凇发展而来，不另叠加雾凇整库 | GPL-3.0，许可证随数据分发 |
| rime-wanxiang-data（万象） | `4b50697bc3fa45ea7f79faebcc731fb42a3b6d8c` | 默认核心词库补缺；只使用字词数据，不复制程序代码或语法模型 | 原创数据为 CC BY 4.0；保留作者署名、来源、改动说明及许可范围 |
| WowType 词级语言模型 `words.lm` | 构建时下载并校验 SHA-256 | 整句排序 | CC BY-SA 4.0（见 `data/SOURCE.txt`） |
| Rust 依赖（含 `windows` 0.62.2、`serde`） | `Cargo.lock`，清单见 [cargo-lock.json](manifests/cargo-lock.json) | 引擎、服务进程、输入法 DLL | 各包声明的许可证，多为 MIT 或 Apache-2.0 |
| Go 依赖 | `windows/app/go.mod`、`go.sum` | mygo 及其传递依赖、`golang.org/x/sys` | 各模块声明的许可证 |
| Go 工具链 | `1.27.4` | Windows 设置程序与构建工具；mygo 的最低要求仍为 1.27.3 | BSD-3-Clause |
| OpenCC 字符与词组映射 | `1.4.1`；生成表固定在 `core/data/s2t.tsv` | 字符与词组级简繁转换，不包含 OpenCC 程序 | Apache-2.0；随包保留许可、作者名单及转换后的表 |
| Unicode CLDR emoji | WowType 固定修订的 `core/src/emoji/cldr.tsv` | 编入引擎的中英文 emoji 关键词 | Unicode-3.0；保留 Unicode 版权声明、原始数据及许可全文，不分发 LDML 规范文档 |
| NSIS 3.13 | mygo 固定二进制下载摘要；项目另固定源码归档摘要，不入库 | 生成安装器 | 通用代码 zlib/libpng、bzip2 模块 bzip2、LZMA 模块 CPL-1.0（含链接例外）；保留完整 COPYING 与源码 |

Windows 行为对照所用的历史资料见[固定基线](https://github.com/Gloridust/WowType/tree/5656e136e9f5fc32837c87bc1a2242ec159a32d7)、[参考修订](https://github.com/Gloridust/WowType/tree/882bd335c0e1484c8e49e00a22c47431a5b9feb4)、[fcitx5 按键外壳](https://github.com/Gloridust/WowType/blob/882bd335c0e1484c8e49e00a22c47431a5b9feb4/fcitx5-addon/src/wowtype_engine.cpp)和 [macOS 候选窗](https://github.com/Gloridust/WowType/blob/882bd335c0e1484c8e49e00a22c47431a5b9feb4/macos/Sources/App/CandidatePanel.swift)。

## 分发核对

- 固定修订的 README 与 Cargo 声明共同记录 WowType 的双许可。安装器保留 MIT 全文、修改说明与署名。原始授权证据留在仓库及来源包，构建时核对摘要。
- 构建归集选定 Windows Rust 依赖图及实际导入的 Go 模块许可原文。独立的 `FreeType-<版本>-Sources.tar.xz` 保留 MPL 模块的原始 zip 和 NSIS 对应源码。安装器保留许可、声明和来源清单。改动或升级后需重新核对。
- `voice/src/wtlocal` 经原作者同意引入，见其 `NOTICE.md`；该上游语音组件不属于本次 Windows 安装包。
- 白霜为 GPL-3.0。独立来源归档中的 `default-data-sources.zip` 保留原始词表、来源头部、转换工具、配置和热词，可用 `--snapshot-root` 重建。该归档只留本地；公开分发前须核对固定修订源码与重建材料的获取方式，见[第三方声明](NOTICE.md)。
- 未修改的词级模型单独按 CC BY-SA 4.0 分发，保留 WowType contributors、LCCC 和中文维基百科署名及发布说明。程序、模型和数据分别登记，不宣称整包统一采用某一种许可。
- 当前 OpenCC 映射由 `tools/opencc2tsv.py` 按 1.4.1 的字符与完整词组数据生成；原始词组输入和生成步骤见脚本说明。生成表、许可及作者名单随包提供，不分发 OpenCC 程序。
- 万象的 CC BY 4.0 适用于其原创字词数据，不覆盖处理脚本或第三方组件。仅合入六张默认核心数据表；随包保留 `WANXIANG-LICENSE-SCOPE.md`、`WANXIANG-NOTICE.md`，并在 `SOURCE.txt` 标明 amzxyz 署名及转换改动。

## mygo 版本约定

涉及 mygo 的任务开始时，核对并跟进上游默认分支（当前为 `main`）的最新开发版。锁定当时的提交和对应的 Go 模块版本，任务中途不追更。同步更新 `windows/app/go.mod`、`go.sum`、`windows/build.ps1` 和 `third_party/` 登记。升级须保留现有功能和能力，通过构建和行为回归验证。若实际验证发现阻碍，记录失败证据并明确说明暂缓原因。

升级时主动适配仍需保留的补丁；旧补丁无法直接应用不构成停留旧版的理由。上游已实现的修复移除重复补丁，并验证原有行为。用户已取消的补丁同步清理相关要求和过时记录。
