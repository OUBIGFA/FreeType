# Windows 输入接入与兼容范围

FreeType 使用 Windows Text Services Framework（TSF）。按键和文档编辑在应用进程内完成；词库、排序与学习由独立服务进程处理。小狼毫和水杉也采用这一层次结构。Issue [#36](https://github.com/OUBIGFA/FreeType/issues/36) 暴露的问题需要从 Windows 接入能力核查，不能靠更换拼音算法解决。

## 本次修复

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
| 组字与上屏 | 通过 TSF 编辑会话、Composition 和 Range | 保留同类机制，以及富文本、临时文档、配对标点的已验证规则 |
| 应用接管候选 | UIElement 的 Begin / Update / End 与候选查询 | 已补齐基础候选接口；每次遵守宿主的显示决定 |
| 无 COM 初始化 | 声明 COMLESS，通过 DLL 类工厂激活 | 已登记；真实无 COM TSF 文档及 DLL 激活分别验证 |
| 中英文状态可读 | 小狼毫发布标准转换模式的 NATIVE 位 | 已补齐状态发布；模式仍由 FreeType 引擎管理 |
| 旧式 IMM32 应用 | TSF 可通过 Windows 兼容桥服务旧应用 | 使用系统桥接，不自建第二套旧式 IME；兼容文档契约已有回归 |
| Windows 搜索等扩展 | 部分实现还有搜索候选、集成候选和显示属性接口 | 本次只补齐基础候选交接，不声称与其全部扩展接口等价 |

参考修订：

- 小狼毫 master [`78ca35b4`](https://github.com/rime/weasel/tree/78ca35b4d2bacd8066ac4379b8ba5b2182b5ada7/WeaselTSF)：Register、CandidateList、KeyEventSink、Composition、Compartment、LanguageBar；正式版 0.17.4 对应 `9cc96e20`，与 master 分开记录
- 水杉 develop [`ca565ea4`](https://github.com/metasequoiaime/msime-windows/tree/ca565ea47fc9411a7fd6a3d8a14c323970110a18/windows/src)：Register、CandidateListUIPresenter、CandidateUiLessPolicy；最新正式版 v0.14.1，本次只核查上述接入文件
- Microsoft：[UI-less 模式](https://learn.microsoft.com/en-us/windows/win32/tsf/uiless-mode-overview)、[线程激活与能力过滤](https://learn.microsoft.com/en-us/windows/win32/api/msctf/nf-msctf-itfthreadmgrex-activateex)、[输入法激活标志](https://learn.microsoft.com/en-us/windows/win32/api/msctf/nf-msctf-itftextinputprocessorex-activateex)

只依据公开接口契约自行实现，没有复制参考项目的代码或引擎。

## 验证边界

`windows/tsf/src/service/prediction_tests/uiless.rs` 使用真实 TSF 管理器、文档、编辑会话和私有桌面。应用侧文本存储及候选显示决策由夹具提供；引擎使用小词库的真实服务实现。它覆盖候选交接、中文上屏、取消、失焦、过期操作、回调重入、无 COM 文档、分页查询、更新及模式发布。普通候选窗的矩形和点击区域也作前后比较。

`windows/tsf/tests/dll.rs` 直接载入真实 DLL，在不初始化 COM 的私有桌面线程激活和停用；仅替代系统注册边界。另保留真实 RichEdit 的 TSF 输入测试。真实服务进程的逐键和后台词库操作测试位于 `tests/windows/test_input_performance.py`。

未激活已安装输入法，因此这些测试不覆盖完整的系统注册、IMM32 自动装载及具体游戏。Issue #36 尚未提供游戏构建版本、窗口模式和可用输入法对照，不能宣称《NBA 2K Online》《魔兽争霸 III》已实测修复。纯旧式接口、游戏自行禁止输入法、反作弊和权限差异仍需在对应游戏现场验证。

基础接口已补齐也不能保证所有应用兼容。后续兼容修复应先记录失败发生在激活、按键、组字、候选或上屏哪一段，再用该段的标准契约回归，避免仅添加程序名例外。
