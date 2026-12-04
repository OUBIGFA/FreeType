# Windows 输入接入与兼容范围

FreeType 使用单个 Windows Text Services Framework（TSF）入口，复用现有候选窗和独立服务进程。本文说明当前分支，正式版是否包含修复以发布说明为准。

## Issue #37 的修正与复测

Issue [#37](https://github.com/OUBIGFA/FreeType/issues/37) 确认：0.2.9 在《NBA2KOnline》0.98.271、《魔兽争霸 III》1.27 的全屏及窗口模式不能输入中文。上次测试包新增独立 IMM32 入口后，用户反馈游戏仍不能输入，并出现重复输入法项。此前的导出和消息测试没有覆盖系统装载及游戏现场，不能据此判断游戏故障已解决。

本次撤回该独立入口。安装器先在当前用户身份下移出“FreeType 兼容”，再提权清理精确属于 `freetype_imm.ime` 的系统登记和文件，最后启用普通 FreeType。其他输入法登记保留。移出失败时停止安装并保留待更新记录；不会继续删除其机器登记。

核查还复现了普通 TSF 输入丢失：宿主拒绝同步编辑会话时，已接收的按键没有写入文档。参考小狼毫 `Composition.cpp` 的 `TF_ES_ASYNCDONTCARE` 做法，改为在回调尚未执行时请求延后写入。已执行的回调不重放，失效焦点不恢复旧组字，最终请求失败会记录错误。

部署参考清风 **v0.121.0**：x64、x86 TSF 分别放入 `%WINDIR%\System32\IME\FreeType` 和 `%WINDIR%\SysWOW64\IME\FreeType`，注册真实系统副本；服务进程路径在注册前写入机器注册表的 64 位视图。保留按 DLL 摘要分目录及现有进程的版本切换机制。

安装新版测试包后重启 Windows，使用 `Win + 空格` 选择 **FreeType**，再分别验证两款游戏的窗口和全屏输入。重启可释放旧组件并刷新输入法列表。清风文档还指出 CS2 依赖受信任签名、Dota 2 按名称筛选；这些是其他游戏的证据，本次没有添加别名或签名，也不能据此宣称目标游戏已修复。

## 已有 TSF 接入

此前 FreeType 没有登记 `UIELEMENTENABLED` 和 `COMLESS` 能力，也没有向应用发布候选 UIElement。Windows 在应用要求这两种能力时会过滤输入法；这种情况下按键回调尚未开始，反复切换中英文也不能补上缺失的接口。

现在输入法提供 `ITfCandidateListUIElementBehavior`，实现候选开始、更新、结束通知及查询、选择、确认和取消。应用可以自行显示候选，也可以允许 FreeType 显示原有候选窗。每次开始输入都重新询问应用，不根据程序名硬编码。注册安装器会为 x64、x86 两个组件登记新增能力。

候选页是否可用不再只由弹窗绘制决定。应用接管显示时，按键仍使用已发布页的编号，异步模型结果仍通过隐藏消息窗口更新。切换焦点、结束组字、停用、联想和提示超时都会结束系统候选；旧接口不能操作新的输入。应用在通知回调中请求确认或取消时，先返回消息循环，再执行编辑，避免在 TSF 通知锁内结束候选。

中英文状态还会写入系统的标准转换模式 `GUID_COMPARTMENT_KEYBOARD_INPUTMODE_CONVERSION`，保留其他转换位。引擎继续拥有模式状态，`OPENCLOSE` 保持打开，沿用既有 Ctrl+空格和按应用模式规则。本次没有登记尚未完整实现的双向 `INPUTMODECOMPARTMENT` 能力。

## 与成熟输入法的对照

以下为固定修订的源码核查，不代表商业输入法内部实现，也不等于各产品在特定游戏中实测通过。

| 输入环节 | 成熟实现 | FreeType 当前处理 |
| --- | --- | --- |
| 输入法与引擎分离 | 小狼毫、水杉均采用应用内 TSF 与独立服务 | 沿用 Rust 服务、命名管道和轻量 DLL |
| 预询问与正式按键 | 小狼毫缓存预询问，兼容重复或缺省回调 | 沿用不推进组字的预询问与正式按键；已有重复回调和直接按下回归 |
| 组字与上屏 | 小狼毫允许 TSF 延后执行编辑会话 | 同步写入被拒后允许异步执行；已执行的写入不重放 |
| 应用接管候选 | UIElement 的 Begin / Update / End 与候选查询 | 已补齐基础候选接口；每次遵守宿主的显示决定 |
| 无 COM 初始化 | 声明 COMLESS，通过 DLL 类工厂激活 | 已登记；真实无 COM TSF 文档及 DLL 激活分别验证 |
| 中英文状态可读 | 小狼毫发布标准转换模式的 NATIVE 位 | 已补齐状态发布；模式仍由 FreeType 引擎管理 |
| 系统部署 | 清风 v0.121.0 将 TSF 放入系统 IME 目录 | 两种架构使用同一 TSF 配置；先登记服务路径，再注册组件 |
| 旧式 IMM32 应用 | 部分应用由 Windows TSF 兼容桥接入 | 保留桥接支持；撤回未经游戏验证的第二入口 |
| Windows 搜索等扩展 | 部分实现还有搜索候选、集成候选和显示属性接口 | 本次只补齐基础候选交接，不声称与其全部扩展接口等价 |

参考修订：

- 小狼毫 master [`78ca35b4`](https://github.com/rime/weasel/tree/78ca35b4d2bacd8066ac4379b8ba5b2182b5ada7/WeaselTSF)：Register、CandidateList、KeyEventSink、Composition、Compartment、LanguageBar；正式版 0.17.4 对应 `9cc96e20`，与 master 分开记录
- 清风 v0.121.0 [`4e49773f`](https://github.com/huanfeng/WindInput/tree/4e49773fb0144a82df84b293eb773e55c0014314)：核对 `InstallPaths.cpp`、`Register.cpp` 与 `docs/design/game-compat-tsf-uielement.md` 的系统部署及游戏证据；未扩大为完整项目审计
- 小狼毫[旧游戏 IMM32 历史报告](https://github.com/rime/home/issues/744)：包含《魔兽争霸 III》，只作为定位线索，不作为 FreeType 游戏实测证据
- 水杉 develop [`ca565ea4`](https://github.com/metasequoiaime/msime-windows/tree/ca565ea47fc9411a7fd6a3d8a14c323970110a18/windows/src)：Register、CandidateListUIPresenter、CandidateUiLessPolicy；最新正式版 v0.14.1，本次只核查上述接入文件
- Microsoft：[UI-less 模式](https://learn.microsoft.com/en-us/windows/win32/tsf/uiless-mode-overview)、[线程激活与能力过滤](https://learn.microsoft.com/en-us/windows/win32/api/msctf/nf-msctf-itfthreadmgrex-activateex)、[输入法激活标志](https://learn.microsoft.com/en-us/windows/win32/api/msctf/nf-msctf-itftextinputprocessorex-activateex)

只依据公开接口契约自行实现，没有复制参考项目的代码或引擎。

## 验证边界

`windows/tsf/src/service/prediction_tests/uiless.rs` 使用真实 TSF 管理器、文档、编辑会话和私有桌面。应用侧文本存储及候选显示决策由夹具提供；引擎使用小词库的真实服务实现。它覆盖候选交接、中文上屏、取消、失焦、过期操作、回调重入、无 COM 文档、分页查询、更新及模式发布。普通候选窗的矩形和点击区域也作前后比较。

`windows/tsf/tests/dll.rs` 直接载入真实 DLL，在不初始化 COM 的私有桌面线程激活和停用；仅替代系统注册边界。另保留真实 RichEdit 的 TSF 输入测试。真实服务进程的逐键和后台词库操作测试位于 `tests/windows/test_input_performance.py`。

`windows/tsf/src/service/prediction_tests/typing.rs` 与 `uiless.rs` 使用真实 TSF 编辑会话，覆盖拒绝同步写入、延迟写入后失焦、写入完成后报错，以及宿主接管候选时的中文上屏。两种架构均运行 TSF 测试。安装测试执行真实 NSIS 钩子，仅替代提权和服务进程边界；覆盖清理顺序、失败中止与重复升级。临时注册表键测试核对精确清理、重复清理及其他输入法保留。

未安装或激活用户的输入法，因此自动测试不覆盖实际机器升级与游戏装载，也不覆盖《NBA2KOnline》0.98.271 和《魔兽争霸 III》1.27。两款游戏仍需现场复测；不能把接口测试通过写成游戏已实测通过。

`%LOCALAPPDATA%\FreeType\logs\tsf.log` 记录程序名、位数、激活开始和完成，以及最终编辑请求失败。日志不记录输入内容，也不增加逐键磁盘写入。游戏仍失败时，可用对应进程的这些记录区分激活与文档写入问题；日志缺失也可能是宿主不允许写文件，不能单独证明组件没有装载。

基础接口已补齐也不能保证所有应用兼容。后续兼容修复应先记录失败发生在激活、按键、组字、候选或上屏哪一段，再用该段的标准契约回归，避免仅添加程序名例外。
