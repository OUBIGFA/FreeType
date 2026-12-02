# 仓库边界与交付约定

2026-11-12 确认创建公开仓库 OUBIGFA/FreeType，默认分支 main。目标是 WowType 的 Windows 移植，前端采用 mygo。同日开始实现 Windows 版，结构见 [Windows 版说明](../docs/WINDOWS.md)。

## 历史与远端

保留 WowType 提交 `1e047f7469f4e2f3da7a8a0cd49dbc8c0b46a0f1` 及其历史，不为清理当前树改写旧提交。

`upstream` 读取 WowType，本地禁用其推送地址；`origin` 指向 FreeType。只推送 `main`，不自动迁移上游其他分支、标签、Release 或通知服务。

WowType 基线没有子模块或 Git LFS 对象。当前仓库不启用符号链接或子模块；将来引入时另行核对来源、固定修订和 Windows 支持。

## 跟踪边界

| 内容 | 处理及原因 |
| --- | --- |
| 输入法源码、测试、锁文件、构建脚本 | 跟踪，保留行为对照和可复现输入 |
| ABI、移植、引擎、数据与使用文档 | 跟踪，与输入法实现直接相关 |
| 程序图标与 logo 源图 | 逐文件登记后跟踪，属于应用资源；多尺寸 ico、托盘 PNG 在构建时生成，不入库 |
| Windows 版源码、安装钩子、构建脚本 | 跟踪；`windows/app/resources/`、`windows/app/build/` 是构建生成物，忽略 |
| 原始分析、旧报告、测试截图 | 不跟踪；有追溯价值的结果保留在 `output/`；公开产品截图须逐文件登记后跟踪 |
| Telegram 机器人、通知脚本与工作流 | 移除，与输入法本体无关 |
| 上游发版工作流 | 移除；FreeType 保留仓库检查、手动 Windows 构建和已批准的每周词库更新工作流；程序发布仍逐版审阅 |
| 本地项目工作约定与代理状态 | 忽略，不公开机器路径和本地操作授权 |
| 第三方来源、许可、二进制登记 | 跟踪，明确标记未完成的许可核对 |
| 缓存、工具链、私人数据、模型、生成的词库数据 | 不跟踪；放 `.local/`（如 `.local/toolchains`、`.local/data`），不预建空目录 |
| 安装器、校验文件、构建记录和日志 | 不跟踪，需要时放 `output/` |
| 一次性文件和测试仓库 | 不跟踪，只放 `_temp/<任务>/`，清理默认进入回收站 |

根 `docs/` 保留输入法技术文档。上游平台记录须标明适用范围。已经移除的报告、截图和自动化仍列入忽略规则，防止误加回来。

`**/_temp/` 必须是根忽略文件最后一个有效规则。二进制只接受精确路径登记，需包含来源、许可证状态、字节数和 SHA-256；不能仅凭扩展名放行。

## 固定安装器与自动交付

代码任务完成后更新固定测试包，再提交并普通推送 `origin/main`。固定版本 `0.0.1`，安装标识 `io.github.oubigfa.freetype`，包路径 `output/release/FreeType-0.0.1-Setup.exe`。完整来源另存同版本 `FreeType-0.0.1-Sources.tar.xz`，只保留本地。同步更新两份产物的 `.sha256` 与 `output/release/build-info.json`。

构建记录必须识别实际源码树、内部构建号、工具链、依赖修订和包摘要。先生成包再提交时，不得把包错误标成另一个源码快照。用户数据目录固定为 `%APPDATA%\FreeType`。

统一构建入口为 `windows/build.ps1`。构建或自动测试失败必须修复或报告，不交付旧包。

此约定不授权新分支、强制推送、标签、公开 Release、外部上传安装器或操作用户已安装的应用。

## 验证范围

统一入口为 `python -X utf8 tools/check_repo.py` 和 `python -X utf8 -m unittest discover -s tests/repository -v`。CI 使用完整历史核对上游归档摘要，不依赖开发机缓存。

登记变更需要重新核对来源和许可证；“已登记”不等于“许可审查通过”。仓库检查核对跟踪边界及来源登记；Windows 版的构建和自动测试入口见 [Windows 版说明](../docs/WINDOWS.md#构建)。

