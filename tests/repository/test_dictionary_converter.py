"""Pin converter capabilities and reject tampered downloaded inputs before staging."""
import hashlib
import importlib
import json
from pathlib import Path
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tools"))


class DictionaryConverterPackagingTests(unittest.TestCase):
    def test_changed_cached_archive_is_rejected(self):
        module = importlib.import_module("prepare_dictionary_converter")
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "input.zip"
            path.write_bytes(b"reviewed input")
            record = {"sha256": hashlib.sha256(path.read_bytes()).hexdigest()}
            self.assertEqual(module.checked_input(record, path), path)
            path.write_bytes(b"changed input")
            with self.assertRaisesRegex(ValueError, "checksum mismatch"):
                module.checked_input(record, path)

    def test_input_only_formats_do_not_become_export_options(self):
        module = importlib.import_module("prepare_dictionary_converter")
        raw = {"schema": 1, "ok": True, "importFormats": [{"id": "rimedb", "name": "快照", "extension": ".txt"}],
               "exportFormats": [{"id": "rime", "name": "Rime", "extension": ".txt"}]}
        data = module.normalized_catalog(json.dumps(raw))
        self.assertEqual([row["id"] for row in data["exportFormats"]], ["rime"])
        self.assertEqual(data["exportFormats"][0]["extension"], ".dict.yaml")
        with self.assertRaisesRegex(ValueError, "catalog"):
            module.normalized_catalog('{"schema":2,"ok":true}')
