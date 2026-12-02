<div align="center">

<img src="dist/FreeType_logo.png" width="160" alt="FreeType logo">

# FreeType

A local Windows Chinese input method. Your input stays on your computer.

[简体中文](README.md) | English

![Platform](https://img.shields.io/badge/platform-Windows%2010%2F11%20x64-555555)

</div>

## What FreeType is

FreeType is a local Chinese input method. The input engine, dictionaries, and learning data run on your computer. Normal Chinese input needs no network. FreeType does not send the text that you type to a server. You can export selected settings and personal data, then import them on another computer.

## Software preview

These are [archived interface examples](https://github.com/OUBIGFA/FreeType/tree/2d5c657336f54e07ed628a59c6cd019f5ed41944/windows/assets/readme). The interface depends on your installed version.

<table>
<tr>
<td><img src="windows/assets/readme/settings-general-installed.png" width="420" alt="FreeType General settings page"><br>General</td>
<td><img src="windows/assets/readme/settings-typing-installed.png" width="420" alt="FreeType Pinyin and Keys settings page"><br>Pinyin and Keys</td>
</tr>
<tr>
<td><img src="windows/assets/readme/settings-features-installed.png" width="420" alt="FreeType Useful Features settings page"><br>Useful Features</td>
<td><img src="windows/assets/readme/settings-dicts-installed.png" width="420" alt="FreeType Dictionaries settings page"><br>Dictionaries</td>
</tr>
</table>

### Candidate window colors

The candidate window has four built-in selected-candidate styles and supports custom colors:

<table align="center">
<tr>
<td><img src="windows/assets/readme/candidate-pink.png" width="260" alt="Pink candidate window"><br>Pink (default)</td>
<td><img src="windows/assets/readme/candidate-blue.png" width="260" alt="Blue candidate window"><br>Blue</td>
</tr>
<tr>
<td><img src="windows/assets/readme/candidate-green.png" width="260" alt="Green candidate window"><br>WeChat green</td>
<td><img src="windows/assets/readme/candidate-sogou.png" width="260" alt="Sogou-style candidate window"><br>Sogou style (no color block)</td>
</tr>
</table>

## Why use FreeType

- **Local input. Your data stays on your computer.** The input engine, dictionaries, and learning data run locally. Normal Chinese input uses no network and sends no typed text to a server.
- **It learns your choices.** Your selected words and word pairs affect the candidate order.
- **It handles typing mistakes.** It can find the right word when nearby keys are pressed or two keys are reversed.
- **It includes open dictionaries.** Baishuang is the main dictionary, supplemented by Wanxiang and project hotwords for everyday language, online terms, and specialist vocabulary.
- **It moves your dictionaries with you.** It can import dictionaries and phrases from Shuishan, Sogou, Rime, and WowType.
- **It gives you input choices.** Use full pinyin, seven double-pinyin schemes, fuzzy pinyin, and several page keys.
- **It makes mixed text easier.** Use Chinese punctuation, paired punctuation, and spaces between Chinese and Latin text.
- **It keeps useful tools close.** Use quick phrases, symbols, emoji, date and time, and a calculator while you type.
- **It lets you set the candidate window.** Change its font, size, layout, number of candidates, and selected style.
- **It keeps your data on your computer.** Dictionaries, learning data, and settings use local files.

## Data and privacy

- Normal Chinese input runs on your computer.
- Dictionaries, settings, learning data, and quick phrases use local files.
- User data is stored in `%APPDATA%\FreeType`.
- Log files are stored in `%LOCALAPPDATA%\FreeType\logs`.
- Clipboard history is off by default.
- When enabled, clipboard history keeps the latest 20 items in memory.
- A learning backup contains personal input habits. Full-settings export lets you choose which data categories to include and optionally encrypt the backup with a password (AES-256); learning data also automatically prunes stale decayed entries and enforces capacity limits. Keep unencrypted backups private and do not share them in public.
- Update checks connect to GitHub, and downloads use its release asset servers. Automatic updates are off by default. Update requests do not include typed text or learning data.
- Cloud sync is off by default. When enabled, settings, dictionaries, and learning data are backed up to your configured WebDAV or S3 storage (with optional backup encryption). Sync passwords and secret keys are excluded from backups.

## Download and start

1. Open the [latest stable release](https://github.com/OUBIGFA/FreeType/releases/latest).
2. Download its `FreeType-<version>-Setup.exe` file.
3. Run the installer.
4. Press Win+Space and select FreeType.

Check the release notes for features available in each version. Development changes may not be in the published installer yet.

## System requirements

FreeType supports Windows 10/11 x64.

After you install or update FreeType, reopen applications that were already running.

## Common questions

### I can type letters only

1. Press Shift once to switch to Chinese.
2. Check that the input method button shows “中”.
3. Open FreeType Settings and check that the input service is running.

### The candidates are hard to read

Open **FreeType Settings → 候选窗与外观 (Candidate Window and Appearance)**. Change the font, font size, layout, or selected style.

### I want one word to appear first

Choose the word more often. FreeType learns your choices. You can also add the word in **Learned Words**.

### I want to use my own dictionary

Open **FreeType Settings → Dictionaries** and select the dictionary file. FreeType shows an import report for Sogou, Rime, and other supported formats.

### I want to save my input habits or all settings

- Learning data only: open **FreeType Settings → Learned Words** and click **Export…**. After you move to another computer or reinstall FreeType, click **Import…**.
- Full settings and data backup: open **FreeType Settings → Data & Sync** and click **Export…**. You can pick which data categories to include and optionally set a backup password to encrypt the file; enter the same password when importing.

## More information

- [Detailed Windows guide](docs/WINDOWS.md)
- [Settings, backup, and restore](docs/WINDOWS.md#一键备份和恢复全部设置)
- [Input method documentation](docs/README.en.md)

FreeType is based on [WowType](https://github.com/Gloridust/WowType). The Windows settings window and tray program use [mygo](https://github.com/egoist/mygo).

## License

FreeType selects [Apache-2.0](third_party/licenses/Apache-2.0-LICENSE.txt) for this code distribution. WowType's original `MIT OR Apache-2.0` dual license is preserved. See [third-party sources and licenses](third_party/README.md) for the authorization record.

Dictionaries, language models, icons, and other third-party components keep their own licenses; bundling them does not relicense them under Apache-2.0. See the [third-party notices](third_party/NOTICE.md) for license texts, attribution, and corresponding source.
