"""Read the actual build outputs without installing or loading the application."""

import hashlib
import json
import os
from pathlib import Path
import subprocess
import unittest


ROOT = Path(__file__).resolve().parents[2]
APP = Path(os.environ.get("FREETYPE_BUILD_APP", ROOT / "windows" / "app")).resolve()


@unittest.skipUnless(os.name == "nt", "Windows resource test")
class ReleaseResourceTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.config = json.loads((APP / "mygo.json").read_text(encoding="utf-8"))
        cls.stage = APP / "build" / "windows-amd64"
        installers = list((APP / "build").rglob(f"freetype-setup-{cls.config['version']}-*.exe"))
        if len(installers) != 1:
            raise RuntimeError("Run windows/build.ps1 to produce exactly one test installer")
        cls.artifacts = [cls.stage / "FreeType.exe", cls.stage / "bin" / "FreeTypeServer.exe",
                         cls.stage / "bin" / "freetype_tsf.dll",
                         cls.stage / "bin" / "x86" / "freetype_tsf.dll", installers[0]]

    def test_all_components_expose_matching_product_and_file_versions(self):
        self.assertEqual(self.config["version"], os.environ.get("FREETYPE_BUILD_VERSION", self.config["version"]))
        script = (
            "[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false); "
            "$paths = $env:FREETYPE_RESOURCE_TEST_PATHS | ConvertFrom-Json; "
            "@($paths | ForEach-Object { $file = Get-Item -LiteralPath $_; "
            "[pscustomobject]@{Path=$file.FullName;Product=$file.VersionInfo.ProductName;"
            "ProductVersion=$file.VersionInfo.ProductVersion;FileVersion=$file.VersionInfo.FileVersion;"
            "NumericVersion=@($file.VersionInfo.FileMajorPart,$file.VersionInfo.FileMinorPart,"
            "$file.VersionInfo.FileBuildPart,$file.VersionInfo.FilePrivatePart);"
            "Description=$file.VersionInfo.FileDescription;Original=$file.VersionInfo.OriginalFilename}"
            " }) | ConvertTo-Json -Compress"
        )
        result = subprocess.run(
            ["powershell", "-NoProfile", "-NonInteractive", "-Command", script],
            env={**os.environ, "FREETYPE_RESOURCE_TEST_PATHS": json.dumps(list(map(str, self.artifacts)))},
            check=True, capture_output=True, text=True, encoding="utf-8", timeout=30,
            creationflags=subprocess.CREATE_NO_WINDOW,
        )
        versions = json.loads(result.stdout)
        self.assertEqual(len(versions), 5)
        for version in versions:
            with self.subTest(path=version["Path"]):
                self.assertEqual(version["Product"], "FreeType")
                self.assertEqual(version["ProductVersion"], self.config["version"])
                self.assertEqual(version["FileVersion"], self.config["version"])
                self.assertEqual(version["NumericVersion"], [int(part) for part in self.config["version"].split(".")] + [0])
                self.assertTrue(version["Description"])
                self.assertTrue(version["Original"])

    def test_input_components_are_tsf_dlls(self):
        # The single TSF component no longer registers a second IMM driver.
        import ctypes
        from ctypes import wintypes
        version = ctypes.WinDLL("version", use_last_error=True)
        version.GetFileVersionInfoSizeW.argtypes = [wintypes.LPCWSTR, ctypes.POINTER(wintypes.DWORD)]
        version.GetFileVersionInfoSizeW.restype = wintypes.DWORD
        version.GetFileVersionInfoW.argtypes = [wintypes.LPCWSTR, wintypes.DWORD, wintypes.DWORD, ctypes.c_void_p]
        version.GetFileVersionInfoW.restype = wintypes.BOOL
        version.VerQueryValueW.argtypes = [ctypes.c_void_p, wintypes.LPCWSTR, ctypes.POINTER(ctypes.c_void_p), ctypes.POINTER(wintypes.UINT)]
        version.VerQueryValueW.restype = wintypes.BOOL
        for path in self.artifacts[2:4]:
            with self.subTest(path=path):
                size = version.GetFileVersionInfoSizeW(str(path), None)
                self.assertGreater(size, 0)
                data = ctypes.create_string_buffer(size)
                self.assertTrue(version.GetFileVersionInfoW(str(path), 0, size, data))
                pointer, length = ctypes.c_void_p(), wintypes.UINT()
                self.assertTrue(version.VerQueryValueW(data, "\\", ctypes.byref(pointer), ctypes.byref(length)))
                fixed = ctypes.cast(pointer, ctypes.POINTER(wintypes.DWORD))
                self.assertEqual(fixed[0], 0xFEEF04BD)
                self.assertEqual((fixed[9], fixed[10]), (2, 0))  # VFT_DLL / no subtype
                self.assertTrue(version.VerQueryValueW(data, "\\VarFileInfo\\Translation", ctypes.byref(pointer), ctypes.byref(length)))
                translation = ctypes.cast(pointer, ctypes.POINTER(wintypes.WORD))
                self.assertEqual((translation[0], translation[1]), (0x0409, 1200))

    def test_binaries_do_not_embed_build_machine_paths(self):
        # Panic and assertion messages must not reveal where this machine keeps the
        # checkout, toolchains or user profile.
        roots = {str(ROOT), os.environ.get("USERPROFILE", "")} - {""}
        needles = set()
        for root in roots:
            for text in {root, root.replace("\\", "/")}:
                needles.update({text.lower().encode("utf-8"), text.lower().encode("utf-16-le")})
        binaries = [path for path in self.stage.rglob("*") if path.suffix.lower() in {".exe", ".dll"}]
        self.assertGreaterEqual(len(binaries), 5)
        for path in binaries:
            with self.subTest(path=path.relative_to(self.stage)):
                data = path.read_bytes().lower()
                self.assertFalse([n for n in needles if n in data], "binary embeds a build machine path")

    def test_installer_payload_contains_notices_and_hashed_license_files(self):
        self.assertTrue((self.stage / "THIRD-PARTY-NOTICES.txt").is_file())
        self.assertEqual((self.stage / "THIRD-PARTY-NOTICES.txt").read_bytes(),
                         (ROOT / "third_party" / "NOTICE.md").read_bytes())
        directory = self.stage / "third-party"
        manifest = json.loads((directory / "manifest.json").read_text(encoding="utf-8"))
        project = manifest["projectLicense"]
        self.assertEqual(project["license"], "MIT")
        self.assertEqual(project["file"], "LICENSE")
        license_text = (self.stage / project["file"]).read_bytes()
        self.assertEqual(license_text, (ROOT / "LICENSE").read_bytes())
        self.assertEqual(hashlib.sha256(license_text).hexdigest(), project["sha256"])
        components = {item["id"]: item for item in manifest["components"]}
        for key in ("engine:wowtype-core", "engine:wowtype-candidate-diagnostics", "ui:wowtype-keyboard"):
            component = components[key]
            self.assertEqual(component["licenseExpression"], "MIT")
            files = {Path(name).name for name in component["licenseFiles"]}
            self.assertIn("WowType-MIT-LICENSE.txt", files)
            self.assertFalse(any("README" in name for name in files))
        self.assertEqual(components["engine:msime-symbol-candidates"]["licenseExpression"], "MPL-2.0")
        stroke = components["data:rime-stroke"]
        self.assertEqual(stroke["licenseExpression"], "LGPL-3.0-only")
        self.assertEqual({Path(name).name for name in stroke["licenseFiles"]},
                         {"rime-stroke-LICENSE.txt", "radical-LICENSE.txt"})
        identifiers = set(components)
        self.assertTrue({"go:github.com/egoist/mygo", "rust:windows", "toolchain:go",
                         "toolchain:rust", "installer:nsis", "ui:FreeFolio",
                         "go:github.com/tphakala/go-mp3", "go:github.com/tphakala/simd",
                         "data:opencc", "asset:octicons", "asset:solar-icons", "engine:wowtype-core", "data:unicode-cldr",
                         "model:word-lm", "data:default"}.issubset(identifiers))
        self.assertNotIn("data:public-suffix-list", identifiers)
        self.assertNotIn("go:golang.org/x/net", identifiers)
        upstreams = json.loads((ROOT / "third_party/manifests/upstreams.json").read_text(encoding="utf-8"))
        sources = {source["name"]: source for source in upstreams["sources"]}
        versions = {item["id"]: item["version"] for item in manifest["components"]}
        self.assertEqual(versions["go:github.com/egoist/mygo"], sources["mygo"]["version"])
        self.assertEqual(versions["ui:FreeFolio"], sources["FreeFolio UI"]["revision"])
        self.assertEqual(manifest["unresolved"], [])
        self.assertEqual(manifest["authorizationRecordSha256"], hashlib.sha256(
            (ROOT / "third_party/manifests/authorization.json").read_bytes()).hexdigest())
        data = next(component for component in manifest["components"] if component["id"] == "data:default")
        self.assertEqual(data["sourceFiles"], [])
        self.assertTrue(any(name.endswith("default-data-sources.zip") for name in data["externalSourceFiles"]))
        self.assertTrue((directory / "SOURCES.txt").is_file())
        self.assertFalse(any(path.is_dir() and path.name == "source" for path in directory.rglob("*")))
        for component in manifest["components"]:
            self.assertTrue(component["licenseFiles"])
            self.assertEqual(component["sourceFiles"], [])
        self.assertFalse((self.stage / "data/lexicon.tsv").exists())
        self.assertTrue((self.stage / "data/lexicon.ftd").is_file())
        source_bundle = os.environ.get("FREETYPE_TEST_SOURCE_BUNDLE")
        if not source_bundle:
            raise RuntimeError("Run windows/build.ps1 with the separate source artifact")
        source_bundle = Path(source_bundle)
        self.assertEqual(source_bundle.name, manifest["sources"]["file"])
        self.assertEqual(hashlib.sha256(source_bundle.read_bytes()).hexdigest(), manifest["sources"]["sha256"])
        for relative, expected in manifest["files"].items():
            with self.subTest(file=relative):
                path = directory / relative
                self.assertTrue(path.resolve().is_relative_to(directory.resolve()))
                self.assertEqual(hashlib.sha256(path.read_bytes()).hexdigest(), expected)
        self.assertNotIn(str(ROOT), json.dumps(manifest, ensure_ascii=False))
