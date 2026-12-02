<div align="center">

<img src="dist/FreeType_logo.png" width="160" alt="FreeType 图标">

# FreeType

本地运行的 Windows 中文输入法

[English](README.en.md) | 简体中文

![Platform](https://img.shields.io/badge/platform-Windows%2010%2F11%20x64-555555)

</div>

## FreeType 是什么

FreeType 是一个本地中文输入法。输入引擎、词库和学习记录都在本机运行。普通中文输入不需要网络，也不会把正在输入的内容发送到服务器。你可以导出所选设置和个人数据，再导入其他电脑。


## 软件预览

以下是[已归档的界面示例](https://github.com/OUBIGFA/FreeType/tree/2d5c657336f54e07ed628a59c6cd019f5ed41944/windows/assets/readme)。具体界面以所用版本为准。

<table>
<tr>
<td><img src="windows/assets/readme/settings-general-installed.png" width="420" alt="FreeType 常规设置页"><br>常规</td>
<td><img src="windows/assets/readme/settings-typing-installed.png" width="420" alt="FreeType 拼音与按键设置页"><br>拼音与按键</td>
</tr>
<tr>
<td><img src="windows/assets/readme/settings-features-installed.png" width="420" alt="FreeType 实用功能设置页"><br>实用功能</td>
<td><img src="windows/assets/readme/settings-dicts-installed.png" width="420" alt="FreeType 词库设置页"><br>词库</td>
</tr>
</table>

### 候选窗颜色

候选窗提供四种内置选中样式，也支持自定义配色：

<table align="center">
<tr>
<td><img src="windows/assets/readme/candidate-pink.png" width="260" alt="粉色候选窗"><br>粉色（默认）</td>
<td><img src="windows/assets/readme/candidate-blue.png" width="260" alt="蓝色候选窗"><br>蓝色</td>
</tr>
<tr>
<td><img src="windows/assets/readme/candidate-green.png" width="260" alt="微信绿候选窗"><br>微信绿</td>
<td><img src="windows/assets/readme/candidate-sogou.png" width="260" alt="搜狗样式候选窗"><br>搜狗样式（无底色块）</td>
</tr>
</table>

## 为什么使用 FreeType

- **本地输入，数据留在电脑上**：输入引擎、词库和学习记录在本机运行。普通中文输入不联网，不向服务器发送正在输入的内容。
- **越用越顺手**：它会根据你的选词和常用词搭配调整候选顺序。
- **打错也能继续**：按错相邻键、两个键顺序反了，也能找到正确候选。
- **内置开源词库**：白霜主词库、万象补充和项目热词，覆盖日常用词、网络用语和专业词。
- **词库容易迁移**：可以导入水杉、搜狗、Rime、WowType 等格式的词库和短语。
- **输入方式灵活**：支持全拼、七种双拼方案、模糊音和多种翻页键。
- **中文排版更自然**：支持中文标点、成对标点和中英文自动加空格。
- **常用内容随时可用**：快捷短语、符号、emoji、日期时间和计算器都可以在输入时使用。
- **设置清楚**：候选窗的字体、字号、方向、数量和颜色都可以调整。
- **数据在自己的电脑上**：词库、学习记录和设置保存在本机。

## 数据和隐私

- 普通中文输入在本机完成。
- 词库、设置、学习记录和快捷短语保存在本机。
- 用户数据目录是 `%APPDATA%\FreeType`。
- 日志目录是 `%LOCALAPPDATA%\FreeType\logs`。
- 剪贴板历史默认关闭。
- 打开剪贴板历史后，最多保留最近 20 条，并保存在内存中。
- 学习备份包含个人输入习惯。一键导出支持按类别勾选数据，并可设置备份密码用 AES-256 加密整份备份；学习记录会自动清理已衰减过期的冷门记录并限制容量上限。请妥善保管未加密备份，不要公开分享。
- 检查软件更新时会连接 GitHub；下载更新时会访问其安装器下载地址。自动更新默认关闭，更新请求不包含输入内容或学习记录。
- 云端同步默认关闭。启用后，设置、词库和学习记录会备份到你配置的 WebDAV 或 S3 存储，并支持开启备份加密；同步账号的密码和密钥不进入备份。

## 下载与上手

1. 打开[正式发布页](https://github.com/OUBIGFA/FreeType/releases/latest)。
2. 下载该版本的 `FreeType-<版本>-Setup.exe`。
3. 运行安装器。
4. 按 Win+Space 选择 FreeType。

已发布功能以对应版本的发布说明为准。开发中的改动可能尚未进入正式安装包。

## 系统要求

FreeType 支持 Windows 10/11 x64。

安装或更新后，请重新打开已经运行的应用。

## 常见问题

### 只能输入英文字母

1. 单按 Shift，切回中文状态。
2. 检查任务栏的输入法按钮是否显示“中”。
3. 打开 FreeType 设置，检查输入法服务是否正在运行。

### 候选窗看不清

打开“FreeType 设置 → 候选窗与外观”，更换字体、字号、排列方向或选中样式。

### 想让某个词排在前面

多次选择这个词。FreeType 会学习你的选择。也可以在“学到的词”中手动添加词语。

### 想使用自己的词库

打开“FreeType 设置 → 词库”，选择词库文件。导入搜狗、Rime 或其他支持的格式时，FreeType 会显示导入结果。

### 想保存输入习惯或全部设置

- 仅备份学习记录：打开“FreeType 设置 → 学到的词”，点击“导出…”。换电脑或重新安装后，再点击“导入…”。
- 一键迁移全部设置和数据：打开“FreeType 设置 → 数据与同步”，点击“导出…”，可勾选要包含的数据类别，并可填写可选的备份密码加密保存；导入加密备份时输入同一密码解锁。

## 相关文档

- [Windows 版详细说明](docs/WINDOWS.md)
- [设置、备份与恢复](docs/WINDOWS.md#一键备份和恢复全部设置)
- [输入法技术文档](docs/README.md)

FreeType 基于 [WowType](https://github.com/Gloridust/WowType)。Windows 设置窗口和托盘程序使用 [mygo](https://github.com/egoist/mygo)。

## 开源协议

FreeType 本次代码分发选择 [Apache-2.0](third_party/licenses/Apache-2.0-LICENSE.txt)。WowType 上游原始代码的 `MIT OR Apache-2.0` 双许可保持不变，授权依据见 [第三方来源与许可](third_party/README.md)。

词库、语言模型、图标及其他第三方组件保留各自的许可，不因同包分发而统一改为 Apache-2.0。原文、署名及源码提供方式见 [第三方声明](third_party/NOTICE.md)。
