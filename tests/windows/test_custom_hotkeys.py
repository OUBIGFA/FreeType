"""Custom shortcut persistence and actual key handling in a private service."""
import json
import os
import unittest

from test_update_handoff import ServerFixture


@unittest.skipUnless(os.name == "nt", "Windows input service")
class CustomHotkeyTests(ServerFixture, unittest.TestCase):
    copy_server = False

    def test_recorded_chords_survive_restart_and_reject_conflicts(self):
        process = self.launch(self.server)
        connection = self.connect()
        self.wait_for(lambda: self.call(connection, "hello", session=True, app="hotkey-test.exe")["status"]["ready"], "dictionary ready")
        config = self.call(connection, "get_config")["config"]
        config.update(hotkey_mode="ctrl+alt+k", hotkey_punct="ctrl+shift+period",
                      hotkey_traditional="f8", hotkey_emoji="ctrl+shift+1",
                      hotkey_english="alt+y", hotkey_radical="alt+u", hotkey_toolbar="alt+v")
        saved = self.call(connection, "set_config", config=config)["config"]

        def key(symbol, modifiers=0, test=False):
            return self.call(connection, "key", key={"keysym": symbol, "modifiers": modifiers, "test": test})["frame"]

        before = self.call(connection, "status")["status"]["mode"]
        self.assertTrue(key(ord("k"), 12, True)["handled"])
        self.assertEqual(self.call(connection, "status")["status"]["mode"], before)
        changed = key(ord("k"), 12)
        self.assertNotEqual(changed["mode"], before)
        self.assertEqual(key(ord("k"), 12 | 32)["mode"], changed["mode"])
        self.assertFalse(key(ord("k"), 13)["handled"])
        self.assertEqual(key(ord("k"), 12)["mode"], before)
        self.assertTrue(key(ord("."), 5)["handled"])
        self.assertTrue(key(0xffbe + 7)["handled"])
        for double in (False, True):
            self.call(connection, "set_config", config=dict(saved, shuangpin=double))
            prefix = "V" if double else "v"
            key(ord(prefix), int(double))
            self.assertEqual(key(32)["title"], "工具栏")
            key(0xff1b)
            self.assertTrue(key(ord("v"), 8, True)["handled"])
            self.assertEqual(key(ord("v"), 8)["title"], "工具栏")
            key(0xff1b)
        key(ord("v"))
        self.assertNotEqual(key(32).get("title"), "工具栏")
        self.call(connection, "set_config", config=dict(saved, toolbar=False))
        self.assertFalse(key(ord("v"), 8)["handled"])

        # Invalid saves report an error and do not overwrite the accepted binding.
        duplicate = dict(saved, hotkey_emoji="ALT+CTRL+K")
        connection.write((json.dumps({"op": "set_config", "config": duplicate}) + "\n").encode())
        rejected = json.loads(connection.readline())
        self.assertFalse(rejected["ok"])
        self.assertIn("相同", rejected["error"])
        self.assertEqual(self.call(connection, "get_config")["config"]["hotkey_emoji"], "ctrl+shift+1")
        connection.close()
        process.terminate()
        process.wait(timeout=10)
        self.launch(self.server)
        connection = self.connect()
        restored = self.call(connection, "get_config")["config"]
        for name in ("mode", "punct", "traditional", "emoji", "english", "radical", "toolbar"):
            self.assertEqual(restored["hotkey_" + name], saved["hotkey_" + name])
