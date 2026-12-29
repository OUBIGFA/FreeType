"""Keep license copying lossless and reject incomplete source disclosures."""

import importlib
import io
import json
import hashlib
import os
from pathlib import Path
import sys
import shutil
import subprocess
import tarfile
import tempfile
import unittest
import zipfile


ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools"))


class ThirdPartyNoticeTests(unittest.TestCase):
    def setUp(self):
        self.assertTrue((ROOT / "tools" / "make_third_party_notices.py").is_file(),
                        "The notice collector has not been implemented")
        self.collector = importlib.import_module("make_third_party_notices")
        scratch = Path(os.environ.get("FREETYPE_TEST_TEMP", ROOT / "_temp" / "notice-tests"))
        scratch.mkdir(parents=True, exist_ok=True)
        self.directory = Path(tempfile.mkdtemp(prefix="notices-", dir=scratch)).resolve()
        self.source = self.directory / "upstream source"
        self.source.mkdir()
        self.output = self.directory / "output"

    def test_preserves_nested_notices_without_copying_source_named_license(self):
        content = "Copyright 原作者\r\nPermission text.\r\n".encode("utf-8")
        (self.source / "LICENSE").write_bytes(content)
        nested = self.source / "vendor"
        nested.mkdir()
        (nested / "NOTICE.md").write_text("Extra attribution", encoding="utf-8")
        (self.source / "license.go").write_text("package example", encoding="utf-8")
        component = self.collector.copy_component(self.output, "go:example.org/sample", "v1.2.3", self.source)
        self.assertEqual(len(component["licenseFiles"]), 2)
        copied = [self.output / name for name in component["licenseFiles"]]
        self.assertIn(content, [path.read_bytes() for path in copied])
        self.assertEqual({path.name for path in copied}, {"LICENSE", "NOTICE.md"})
        self.assertNotIn(str(self.directory), json.dumps(component))

    def test_missing_license_stops_collection(self):
        with self.assertRaisesRegex(ValueError, "license|许可"):
            self.collector.copy_component(self.output, "go:example.org/missing", "v1.0.0", self.source)

    def test_mpl_notice_requires_and_preserves_corresponding_source(self):
        (self.source / "LICENSE").write_text("Mozilla Public License Version 2.0", encoding="utf-8")
        with self.assertRaisesRegex(ValueError, "source|源码"):
            self.collector.copy_component(self.output, "go:example.org/mpl", "v1.0.0", self.source)
        archive = self.directory / "v1.0.0.zip"
        archive.write_bytes(b"exact upstream source archive")
        component = self.collector.copy_component(self.output, "go:example.org/mpl", "v1.0.0",
                                                  self.source, source_archive=archive)
        self.assertEqual(len(component["sourceFiles"]), 1)
        self.assertEqual((self.output / component["sourceFiles"][0]).read_bytes(), archive.read_bytes())

    def test_json_stream_reads_multiple_module_records(self):
        values = list(self.collector.json_stream('  {"Module":{"Path":"first"}}\n{}\n{"Module":{"Path":"second"}}'))
        self.assertEqual(values, [{"Module": {"Path": "first"}}, {}, {"Module": {"Path": "second"}}])

    def test_distribution_keeps_notices_and_moves_sources_to_verified_archive(self):
        (self.source / "LICENSE").write_text("Mozilla Public License Version 2.0", encoding="utf-8")
        archive = self.directory / "module.zip"
        archive.write_bytes(b"exact source")
        component = self.collector.copy_component(self.output, "go:example.org/mpl", "v1", self.source,
                                                  source_archive=archive)
        record = {"format": 1, "components": [component], "unresolved": [],
                  "files": {p.relative_to(self.output).as_posix(): hashlib.sha256(p.read_bytes()).hexdigest()
                            for p in self.output.rglob("*") if p.is_file()}}
        (self.output / "manifest.json").write_text(json.dumps(record), encoding="utf-8")
        self.assertTrue(hasattr(self.collector, "export_distribution"), "Missing separate source delivery")
        destination = self.directory / "installed-notices"
        bundle = self.directory / "FreeType-0.0.1-Sources.tar.xz"
        result = self.collector.export_distribution(self.output, destination, bundle)
        self.assertEqual((destination / component["licenseFiles"][0]).read_bytes(),
                         (self.source / "LICENSE").read_bytes())
        self.assertFalse((destination / component["sourceFiles"][0]).exists())
        self.assertEqual(result["components"][0]["sourceFiles"], [])
        self.assertEqual(result["sources"]["sha256"], hashlib.sha256(bundle.read_bytes()).hexdigest())
        with tarfile.open(bundle) as contents:
            self.assertEqual(contents.extractfile(component["sourceFiles"][0]).read(), b"exact source")
            self.assertEqual(contents.extractfile(component["licenseFiles"][0]).read(),
                             (self.source / "LICENSE").read_bytes())
        # A changed source must stop delivery instead of advertising a mismatched archive.
        (self.output / component["sourceFiles"][0]).write_bytes(b"corrupt source")
        with self.assertRaisesRegex(ValueError, "snapshot changed"):
            self.collector.export_distribution(self.output, self.directory / "bad-notices", self.directory / "bad.tar.xz")

    def test_default_source_archive_keeps_only_inputs_used_by_generation(self):
        (self.source / "dicts").mkdir()
        (self.source / "main.dict.yaml").write_text("import_tables:\n  - dicts/base\n  - dicts/skip\n...\n", encoding="utf-8")
        for name in ("base", "skip", "unused", "extra", "english"):
            (self.source / f"dicts/{name}.dict.yaml").write_text("...\n你\tni\t100\n", encoding="utf-8")
        (self.source / "LICENSE").write_text("fixture license", encoding="utf-8")
        model = self.directory / "model-license.txt"
        model.write_text("model license", encoding="utf-8")
        sources = [{"name": "primary", "dictionary": "main.dict.yaml", "skipImports": ["dicts/skip"],
                    "extraChars": ["dicts/extra.dict.yaml"], "english": ["dicts/english.dict.yaml"]}]
        archive = self.directory / "source.zip"
        self.collector.archive_default_sources(archive, sources, [self.source], model)
        with zipfile.ZipFile(archive) as contents:
            for name in ("LICENSE", "third_party/licenses/WowType-MIT-LICENSE.txt"):
                self.assertEqual(contents.read(name), (ROOT / name).read_bytes())
            self.assertIn("primary/dicts/base.dict.yaml", contents.namelist())
            self.assertIn("primary/dicts/extra.dict.yaml", contents.namelist())
            self.assertIn("primary/dicts/english.dict.yaml", contents.namelist())
            self.assertNotIn("primary/dicts/unused.dict.yaml", contents.namelist())
            self.assertNotIn("primary/dicts/skip.dict.yaml", contents.namelist())

    def test_upstream_permission_is_verified_from_the_pinned_declaration(self):
        self.assertTrue(hasattr(self.collector, "check_authorization"), "Authorization verification is missing")
        record = self.collector.check_authorization(ROOT)
        self.assertEqual(record["project"]["license"], "MIT")
        for key in ("wowtype", "wowtypeKeyboard", "wowtypeDiagnostics"):
            self.assertEqual(record[key]["licenseExpression"], "MIT OR Apache-2.0")
            self.assertEqual(record[key]["distributionLicense"], "MIT")
        self.assertEqual(record["wowtype"]["revision"], "5656e136e9f5fc32837c87bc1a2242ec159a32d7")

    def test_unicode_authorization_matches_tracked_source(self):
        record = json.loads((ROOT / "third_party/manifests/authorization.json").read_text(encoding="utf-8"))
        source = subprocess.check_output(["git", "show", ":" + record["unicode"]["source"]], cwd=ROOT)
        self.assertEqual(hashlib.sha256(source).hexdigest(), record["unicode"]["sourceSha256"])

    def test_changed_authorization_evidence_is_rejected(self):
        self.assertTrue(hasattr(self.collector, "check_authorization"), "Authorization verification is missing")
        record = self.collector.check_authorization(ROOT)
        inputs = ["third_party/manifests/authorization.json", "third_party/manifests/default-data.json",
                  record["project"]["file"], record["wowtype"]["licenseText"], record["wowtype"]["package"]["file"],
                  record["wowtypeKeyboard"]["source"]["file"], record["wordModel"]["notice"]["file"],
                  record["unicode"]["source"]]
        inputs.extend(record[key]["readme"]["file"] for key in ("wowtype", "wowtypeKeyboard", "wowtypeDiagnostics"))
        for name in inputs:
            destination = self.source / name
            destination.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(ROOT / name, destination)
        self.collector.check_authorization(self.source)
        for name in inputs[2:]:
            with self.subTest(file=name):
                (self.source / name).write_text("All rights reserved", encoding="utf-8")
                with self.assertRaisesRegex(ValueError, "evidence|changed"):
                    self.collector.check_authorization(self.source)
                shutil.copyfile(ROOT / name, self.source / name)
        record["wowtypeKeyboard"]["distributionLicense"] = "Apache-2.0"
        (self.source / inputs[0]).write_text(json.dumps(record), encoding="utf-8")
        with self.assertRaisesRegex(ValueError, "MIT distribution"):
            self.collector.check_authorization(self.source)

    def test_default_sources_keep_data_headers_and_exclude_upstream_programs(self):
        self.assertTrue(hasattr(self.collector, "archive_default_sources"), "Corresponding source archive is missing")
        data = self.source / "dicts"
        data.mkdir()
        content = "# Original data author\n...\n你好\tni hao\t1\n".encode("utf-8")
        (data / "base.dict.yaml").write_bytes(content)
        (self.source / "LICENSE").write_text("Data license", encoding="utf-8")
        (self.source / "not-distributable.py").write_text("raise RuntimeError()", encoding="utf-8")
        model_license = self.directory / "CC-BY-SA-4.0.txt"
        model_license.write_text("Model license", encoding="utf-8")
        archive = self.directory / "sources.zip"
        sources = [{"name": "rime-wanxiang-data", "revision": "1" * 40, "archiveSha256": "2" * 64}]
        self.collector.archive_default_sources(archive, sources, [self.source], model_license)
        with zipfile.ZipFile(archive) as snapshot:
            self.assertEqual(snapshot.read("rime-wanxiang-data/dicts/base.dict.yaml"), content)
            self.assertNotIn("rime-wanxiang-data/not-distributable.py", snapshot.namelist())
            self.assertIn("tools/make_default_data.py", snapshot.namelist())
            record = json.loads(snapshot.read("source-manifest.json"))
            self.assertEqual(record["files"]["rime-wanxiang-data/dicts/base.dict.yaml"],
                             hashlib.sha256(content).hexdigest())

    def test_explicit_mpl_text_is_not_rejected_for_its_filename(self):
        (self.source / "MPL-2.0.txt").write_text("Mozilla Public License Version 2.0", encoding="utf-8")
        archive = self.directory / "public_suffix_list.dat"
        archive.write_bytes(b"// Public Suffix List source")
        component = self.collector.copy_component(self.output, "data:public-suffix-list", "revision",
                                                  self.source, ["MPL-2.0.txt"], archive)
        self.assertEqual(len(component["licenseFiles"]), 1)
        self.assertEqual(len(component["sourceFiles"]), 1)

    def test_explicit_cc_license_is_not_rejected_for_its_filename(self):
        content = b"Attribution-ShareAlike 4.0 International\nCreative Commons license text\n"
        (self.source / "CC-BY-SA-4.0.txt").write_bytes(content)
        component = self.collector.copy_component(self.output, "data:word-model", "revision",
                                                  self.source, ["CC-BY-SA-4.0.txt"])
        self.assertEqual(len(component["licenseFiles"]), 1)
        self.assertEqual((self.output / component["licenseFiles"][0]).read_bytes(), content)

    def test_attribution_alone_does_not_replace_license_text(self):
        (self.source / "NOTICE.md").write_text("Model authors: WowType contributors", encoding="utf-8")
        with self.assertRaisesRegex(ValueError, "No license text"):
            self.collector.copy_component(self.output, "data:word-model", "revision",
                                          self.source, ["NOTICE.md"])

    def test_nsis_notices_come_from_source_without_an_installed_compiler(self):
        self.assertTrue(hasattr(self.collector, "collect_nsis"), "NSIS source collection is missing")
        archive = self.directory / "nsis-3.13-src.tar.bz2"
        contents = {"COPYING": b"NSIS licenses\r\n", "Contrib/Modern UI 2/License.txt": b"Modern UI license\r\n"}
        with tarfile.open(archive, "w:bz2") as snapshot:
            for name, content in contents.items():
                member = tarfile.TarInfo("nsis-3.13-src/" + name)
                member.size = len(content)
                snapshot.addfile(member, io.BytesIO(content))
        component = self.collector.collect_nsis(self.output, archive, "3.13")
        self.assertEqual(len(component["licenseFiles"]), 2)
        for relative, content in contents.items():
            self.assertEqual((self.output / "installer/nsis@3.13" / relative).read_bytes(), content)
        self.assertEqual((self.output / component["sourceFiles"][0]).read_bytes(), archive.read_bytes())

    def test_go_runtime_preserves_vendored_notices_but_not_compiler_dependencies(self):
        self.assertTrue(hasattr(self.collector, "collect_go_runtime"), "Go runtime collection is missing")
        (self.source / "LICENSE").write_bytes(b"Go license")
        runtime = self.source / "src/vendor/golang.org/x/crypto"
        runtime.mkdir(parents=True)
        (runtime / "LICENSE").write_bytes(b"Vendored crypto license")
        compiler = self.source / "src/cmd/vendor/example"
        compiler.mkdir(parents=True)
        (compiler / "LICENSE").write_bytes(b"Build-only license")
        component = self.collector.collect_go_runtime(self.output, self.source, "go1.27.4")
        self.assertEqual(len(component["licenseFiles"]), 2)
        copied = [self.output / name for name in component["licenseFiles"]]
        self.assertEqual({path.read_bytes() for path in copied}, {b"Go license", b"Vendored crypto license"})
