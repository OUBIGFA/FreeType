"""Pinned complete symbol dictionary: bytes, structure and attribution travel together."""
import hashlib
import json
from pathlib import Path
import unittest

ROOT = Path(__file__).resolve().parents[2]

class SymbolSourceTests(unittest.TestCase):
    def test_complete_upstream_dictionary_is_byte_identical(self):
        manifest = json.loads((ROOT / 'third_party/manifests/symbols.json').read_text(encoding='utf-8'))
        raw = (ROOT / manifest['path']).read_bytes()
        self.assertEqual(len(raw), manifest['bytes'])
        self.assertEqual(hashlib.sha256(raw).hexdigest(), manifest['sha256'])
        rows = [row.split('\t') for row in raw.decode('utf-8').splitlines() if row and not row.startswith('#')]
        self.assertGreater(len(rows), 400)
        for row in rows:
            self.assertEqual(len(row), 3, row)
            self.assertTrue(1 <= len(row[2].split(' ')) <= 6, row)
        self.assertTrue((ROOT / manifest['licenseEvidence']).is_file())
