# Windows 输入接入与兼容范围

FreeType 使用单个 Windows Text Services Framework（TSF）入口，复用现有候选窗和独立服务进程。本文说明当前分支，正式版是否包含修复以发布说明为准。

## Issue #51 的修正

Issue [#51](https://github.com/OUBIGFA/FreeType/issues/51) 报告：在 Microsoft Store 的搜索框中能输入拼音，但看不到候选窗。

核查属实。本机 Store 沙盒目录下的 `tsf.log` 记录 `WinStore.App.exe` 设置候选窗 owner 失败，错误为「参数错误」（0x80070057）。Store 运行在 AppContainer 沙盒中，TSF 给出的视图窗口在沙盒外。用独立的 AppContainer 探针进程复现：把沙盒外窗口设为 owner 时，`SetWindowLongPtr` 返回 87，`CreateWindowEx` 返回 5（拒绝访问）。候选窗没有 owner，在 Store 中不显示。

Microsoft 的[输入法要求](https://learn.microsoft.com/en-us/windows/apps/develop/input/input-method-editor-requirements#owned-window)规定候选窗必须有 owner：用 `ITfContextView::GetWnd` 的窗口，不可用时改用 `GetFocus`。现在视图窗口不能作 owner 时，也改用本线程的焦点窗口。焦点窗口属于应用自己的进程，可以作 owner。两者都不可用时，仍记录「关联候选窗失败」。视图窗口可用时，owner 不变。

私有桌面测试用不能作 owner 的窗口触发同类失败，确认候选窗改用焦点窗口作 owner 并正常显示；没有焦点窗口时如实报错。UWP 应用不能在私有桌面中运行，因此未在 Store 中实机验证。

## Issue #47 的修正

Issue [#47](https://github.com/OUBIGFA/FreeType/issues/47) 报告：0.2.9 起，《战舰世界》内能输入中文，但看不到候选窗；0.2.8 正常。

核查属实。0.2.9 起，FreeType 向应用发布候选 UIElement，并在应用回答 `pbShow=FALSE` 时隐藏自己的候选窗。按 Microsoft 文档，`pbShow=FALSE` 只表示应用**可能**自行显示，不保证一定显示。《战舰世界》作出这个回答后没有显示候选，所以两边都不显示。报告者日志中该游戏的激活标志有 `0x4`（`UIELEMENTENABLEDONLY`），也有 `0x0`，因此不能只凭激活标志判断。水杉 PR [#1315](https://github.com/metasequoiaime/msime-windows/pull/1315) 记录了同一游戏的同类现象。

现在「候选窗与外观 → 预编辑与位置 → 应用自绘时仍显示候选窗」默认开启。开启时，FreeType 不管应用的回答和激活标志，都显示原有候选窗；候选列表仍照常发布给应用。如果某个游戏自己也显示候选，就会出现两份候选；这时可以关闭该开关，恢复 0.2.9 至 0.2.11 的行为。旧配置缺少此字段时按开启处理。

报告中「11 月底由游戏内界面显示候选」无法从代码复现：0.2.8 及更早版本没有发布候选 UIElement。降级时 `System32`、`SysWOW64` 下的 `current.txt` 由当时的旧安装器处理，0.2.8 安装器只写 Program Files，已发布的旧版本无法补改；0.2.10 起的安装器同时更新两处版本指针。

## Issue #42 的修正

已在私有桌面的真实 TSF 编辑会话中复现一种文字覆盖：应用终止组字后，先前排队的编辑仍会在同一输入框执行。如果应用已改变选区，旧拼音会替换选中文字；也可能重新打开已结束的组字。

现在宿主终止组字时会同时作废这次组字的待执行编辑，保留文档内容和选区。后续输入正常开始新组字。回归覆盖延迟的拼音更新、取消、上屏，以及连续输入的提交顺序。Issue 尚未提供具体应用和操作步骤，因此此结果不代表已验证报告者的实际场景。

## Issue #37 的修正

Issue [#37](https://github.com/OUBIGFA/FreeType/issues/37) 报告部分游戏不能输入中文。上次测试包新增的独立 IMM32 入口造成重复输入法项。

本次撤回该独立入口，恢复单个 FreeType。安装器直接提权注册普通 TSF 并启用；不再处理旧测试包遗留的兼容项。

核查还复现了普通 TSF 输入丢失：宿主拒绝同步编辑会话时，已接收的按键没有写入文档。参考小狼毫 `Composition.cpp` 的 `TF_ES_ASYNCDONTCARE` 做法，改为在回调尚未执行时请求延后写入。已执行的回调不重放，失效焦点不恢复旧组字，最终请求失败会记录错误。

部署参考清风 **v0.121.0**：x64、x86 TSF 分别放入 `%WINDIR%\System32\IME\FreeType` 和 `%WINDIR%\SysWOW64\IME\FreeType`，注册真实系统副本；服务进程路径在注册前写入机器注册表的 64 位视图。保留按 DLL 摘要分目录及现有进程的版本切换机制。

## 已有 TSF 接入

此前 FreeType 没有登记 `UIELEMENTENABLED` 和 `COMLESS` 能力，也没有向应用发布候选 UIElement。Windows 在应用要求这两种能力时会过滤输入法；这种情况下按键回调尚未开始，反复切换中英文也不能补上缺失的接口。

现在输入法提供 `ITfCandidateListUIElementBehavior`，实现候选开始、更新、结束通知及查询、选择、确认和取消。默认无论应用如何回答都显示原有候选窗（见 Issue #47）；关闭「应用自绘时仍显示候选窗」后，每次开始输入都重新询问应用，由应用决定是否自行显示。不根据程序名硬编码。注册安装器会为 x64、x86 两个组件登记新增能力。

候选页是否可用不再只由弹窗绘制决定。应用接管显示时，按键仍使用已发布页的编号，异步模型结果仍通过隐藏消息窗口更新。切换焦点、结束组字、停用、联想和提示超时都会结束系统候选；旧接口不能操作新的输入。应用在通知回调中请求确认或取消时，先返回消息循环，再执行编辑，避免在 TSF 通知锁内结束候选。

中英文状态还会写入系统的标准转换模式 `GUID_COMPARTMENT_KEYBOARD_INPUTMODE_CONVERSION`，保留其他转换位。引擎继续拥有模式状态，`OPENCLOSE` 保持打开，沿用既有 Ctrl+空格和按应用模式规则。本次没有登记尚未完整实现的双向 `INPUTMODECOMPARTMENT` 能力。

## 与成熟输入法的对照

以下为固定修订的源码核查，不代表商业输入法内部实现，也不等于各产品在特定游戏中实测通过。

| 输入环节 | 成熟实现 | FreeType 当前处理 |
| --- | --- | --- |
| 输入法与引擎分离 | 小狼毫、水杉均采用应用内 TSF 与独立服务 | 沿用 Rust 服务、命名管道和轻量 DLL |
| 预询问与正式按键 | 小狼毫缓存预询问，兼容重复或缺省回调 | 沿用不推进组字的预询问与正式按键；已有重复回调和直接按下回归 |
| 组字与上屏 | 小狼毫允许 TSF 延后执行编辑会话 | 同步写入被拒后允许异步执行；已执行的写入不重放 |
| 候选窗 owner | 微软 SampleIME、CorvusSKK 以 `GetWnd` 的窗口为 owner 创建候选窗；微软要求该窗口不可用时改用 `GetFocus` | 沿用；视图窗口在沙盒外、不能作 owner 时也改用 `GetFocus` |
| 应用接管候选 | UIElement 的 Begin / Update / End 与候选查询；水杉对部分游戏忽略 `pbShow=FALSE` | 已补齐基础候选接口；默认仍显示候选窗，关闭开关后遵守宿主的显示决定 |
| 无 COM 初始化 | 声明 COMLESS，通过 DLL 类工厂激活 | 已登记；真实无 COM TSF 文档及 DLL 激活分别验证 |
| 中英文状态可读 | 小狼毫发布标准转换模式的 NATIVE 位 | 已补齐状态发布；模式仍由 FreeType 引擎管理 |
| 系统部署 | 清风 v0.121.0 将 TSF 放入系统 IME 目录 | 两种架构使用同一 TSF 配置；先登记服务路径，再注册组件 |
| 旧式 IMM32 应用 | 部分应用由 Windows TSF 兼容桥接入 | 保留桥接支持；撤回未经游戏验证的第二入口 |
| Windows 搜索等扩展 | 部分实现还有搜索候选、集成候选和显示属性接口 | 本次只补齐基础候选交接，不声称与其全部扩展接口等价 |

参考修订：

- 小狼毫 master [`78ca35b4`](https://github.com/rime/weasel/tree/78ca35b4d2bacd8066ac4379b8ba5b2182b5ada7/WeaselTSF)：Register、CandidateList、KeyEventSink、Composition、Compartment、LanguageBar；正式版 0.17.4 对应 `9cc96e20`，与 master 分开记录
- 清风 v0.121.0 [`4e49773f`](https://github.com/huanfeng/WindInput/tree/4e49773fb0144a82df84b293eb773e55c0014314)：核对 `InstallPaths.cpp`、`Register.cpp` 与 `docs/design/game-compat-tsf-uielement.md` 的系统部署及游戏证据；未扩大为完整项目审计
- 水杉 develop [`ca565ea4`](https://github.com/metasequoiaime/msime-windows/tree/ca565ea47fc9411a7fd6a3d8a14c323970110a18/windows/src)：Register、CandidateListUIPresenter、CandidateUiLessPolicy；最新正式版 v0.14.1，本次只核查上述接入文件
- Microsoft SampleIME [`d57fb8ce`](https://github.com/microsoft/Windows-classic-samples/blob/d57fb8ce9fff44fe409a8278c438f710625c3ac2/Samples/IME/cpp/SampleIME/CandidateWindow.cpp)：只核对候选窗的创建与 owner
- CorvusSKK master [`bb164cc2`](https://github.com/nathancorvussolis/corvusskk/blob/bb164cc296557f86863d20cce676d609f7d565de/imcrvtip/CandidateWindow.cpp)：只核对候选窗的创建与 owner；最新正式版 3.3.6
- Microsoft：[UI-less 模式](https://learn.microsoft.com/en-us/windows/win32/tsf/uiless-mode-overview)、[线程激活与能力过滤](https://learn.microsoft.com/en-us/windows/win32/api/msctf/nf-msctf-itfthreadmgrex-activateex)、[输入法激活标志](https://learn.microsoft.com/en-us/windows/win32/api/msctf/nf-msctf-itftextinputprocessorex-activateex)

只依据公开接口契约自行实现，没有复制参考项目的代码或引擎。

## 验证边界

`windows/tsf/src/service/prediction_tests/uiless.rs` 使用真实 TSF 管理器、文档、编辑会话和私有桌面。应用侧文本存储及候选显示决策由夹具提供；引擎使用小词库的真实服务实现。它覆盖候选交接、中文上屏、取消、失焦、过期操作、回调重入、无 COM 文档、分页查询、更新及模式发布。普通候选窗的矩形和点击区域也作前后比较。默认开关下，宿主回答 `pbShow=FALSE`（激活标志为 `0` 或 `UIELEMENTENABLEDONLY`）时仍显示候选窗，矩形和点击区域与普通宿主一致。未在《战舰世界》实机验证。

`windows/tsf/tests/dll.rs` 直接载入真实 DLL，在不初始化 COM 的私有桌面线程激活和停用；仅替代系统注册边界。另保留真实 RichEdit 的 TSF 输入测试。真实服务进程的逐键和后台词库操作测试位于 `tests/windows/test_input_performance.py`。

`windows/tsf/src/service/prediction_tests/typing.rs` 与 `uiless.rs` 使用真实 TSF 编辑会话，覆盖拒绝同步写入、延迟写入后失焦、写入完成后报错，以及宿主接管候选时的中文上屏。两种架构均运行 TSF 测试。安装测试执行真实 NSIS 钩子，仅替代提权和服务进程边界；覆盖注册、启用和启动的顺序，注册失败时中止，以及重复升级。

`%LOCALAPPDATA%\FreeType\logs\tsf.log` 记录程序名、位数、激活开始和完成，以及最终编辑请求失败。日志不记录输入内容，也不增加逐键磁盘写入。应用仍不能输入时，可用对应进程的这些记录区分激活与文档写入问题；日志缺失也可能是宿主不允许写文件，不能单独证明组件没有装载。

基础接口已补齐也不能保证所有应用兼容。后续兼容修复应先记录失败发生在激活、按键、组字、候选或上屏哪一段，再用该段的标准契约回归，避免仅添加程序名例外。
