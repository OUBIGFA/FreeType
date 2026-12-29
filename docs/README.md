# 输入法技术文档

[English](README.en.md) | 简体中文

FreeType 支持 Windows。这里介绍输入引擎、C 接口和 Windows 应用。Linux 和 macOS 资料仅供技术对照。

- [Windows 版说明](WINDOWS.md)：Windows 结构、输入行为、词库导入、数据目录、构建和验证范围。
- [界面设计规范](UI-DESIGN.md)：设置窗口的颜色、间距、字号、组件和截图验收；候选窗等锁定界面的现有取值。
- [Windows 本地测试指南](WINDOWS-ACCEPTANCE.md)：按需执行的安装、升级、卸载与应用输入测试，不作为交付或发布前置条件。
- [C ABI](ABI.md)：平台外壳调用 Rust 核心的接口。
- [macOS 移植记录](PORTING.md)：历史设计与验证记录；不是 FreeType 当前实施计划。
- [引擎说明](ENGINE.md)：拼音、候选词和排序实现。
- [数据来源](DATA.md)：词库、模型和数据格式。
- [语音说明](VOICE.md)：Linux 语音实现及其限制。
- [已知限制](LIMITATIONS.md)：FreeType Windows 版的能力边界。
- [用法示例](USAGE.md) 和 [Linux 配置对照](CONFIG.md) 仅供参考。Windows 操作见 [Windows 版说明](WINDOWS.md)。
- [Linux 安装说明](INSTALL.md)：保留的 Linux 构建信息，不是 Windows 安装指南。

固定测试包约定见 [仓库边界](../references/repository-boundaries.md#固定安装器与自动交付)。已发布功能见[正式发布记录](https://github.com/OUBIGFA/FreeType/releases)。第三方来源和许可状态见 [第三方来源与许可](../third_party/README.md)。
