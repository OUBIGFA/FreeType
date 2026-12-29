# Input method documentation

[简体中文](README.md) | English

FreeType supports Windows. These guides cover the input engine, C API, and Windows application. The Linux and macOS documents are for reference only.

- [Windows version](WINDOWS.md): Windows structure, input behavior, dictionary import, data paths, build, and verification scope.
- [UI design guide](UI-DESIGN.md) (Chinese): colors, spacing, type, components and screenshot checks for the settings window; current values of the locked typing surfaces.
- [Local Windows testing](WINDOWS-ACCEPTANCE.md): optional installation, upgrade, uninstall, and application input tests. These tests are not delivery or release prerequisites.
- [C ABI](ABI.md): the interface between platform shells and the Rust core.
- [macOS porting record](PORTING.md): historical design and verification. This is not the current FreeType implementation plan.
- [Engine](ENGINE.md): pinyin, candidates, and ranking.
- [Data sources](DATA.md): dictionaries, models, and data formats.
- [Voice](VOICE.md): the Linux voice implementation and its limits.
- [Known limits](LIMITATIONS.md): current limits of FreeType for Windows.
- [Usage examples](USAGE.md) and [Linux configuration](CONFIG.md) are historical references. For Windows operations, use the [Windows guide](WINDOWS.md).
- [Linux installation](INSTALL.md): retained Linux build information. It is not the Windows installation guide.

See the [project README](../README.en.md) for the product overview and [repository boundaries](../references/repository-boundaries.md#固定安装器与自动交付) for test build rules. Check [release records](https://github.com/OUBIGFA/FreeType/releases) for published features. See [Third-party sources and licenses](../third_party/README.md) for sources, revisions, and license status.

Most technical pages remain in Chinese. The English index points to the same source documents so that file names and implementation boundaries stay consistent.
