"""Voice shortcut through the real service and its real recognition child, without a desktop."""

import os
import statistics
import subprocess
import time
import unittest

import test_input_performance as performance
from test_update_handoff import ServerFixture

F8 = 0xFFBE + 7


@unittest.skipUnless(os.name == "nt", "Windows voice service")
class VoiceServiceTests(ServerFixture, unittest.TestCase):
    copy_server = False
    ready = performance.InputPerformanceTests.ready

    def key(self, connection, keysym, test=False):
        return self.call(connection, "key", key={"keysym": keysym, "modifiers": 0, "test": test})["frame"]

    def enable(self, connection):
        config = self.call(connection, "get_config")["config"]
        config.update(voice_enabled=True, hotkey_voice="f8", voice_sound=False)
        self.call(connection, "set_config", config=config)

    def test_shortcut_gives_feedback_and_reports_a_missing_model(self):
        _, connection = self.ready()
        self.enable(connection)
        # No focus report: a TSF client that reconnected after a service restart.
        self.assertTrue(self.key(connection, F8, test=True)["handled"])
        frame = self.key(connection, F8)
        self.assertTrue(frame["handled"])
        self.assertNotEqual(frame["voice_token"], 0)
        self.assertEqual(frame["hint"], "正在聆听 ▁▁▁▁▁")
        token = frame["voice_token"]
        deadline = time.monotonic() + 20
        while frame.get("voice_token") == token:
            self.assertLess(time.monotonic(), deadline, "the recognition child never answered")
            time.sleep(0.1)
            frame = self.call(connection, "poll_voice", token=token)["frame"]
        # The private data directory has no model: the child says so before
        # opening the microphone, and nothing is committed.
        self.assertIn("语音模型未下载", frame["hint"])
        self.assertIsNone(frame.get("commit"))
        # The recognition child stays for the next recording, and leaves with the service.
        self.assertTrue(self.voice_children(), "the recognition child is kept warm")
        self.call(connection, "shutdown")
        self.wait_for(lambda: not self.voice_children(), "the recognition child outlived the service")

    def voice_children(self):
        query = ("Get-CimInstance Win32_Process -Filter \"Name='FreeTypeServer.exe'\" | "
                 "Where-Object { $_.CommandLine -like '*--voice-host*' -and $_.CommandLine -like '*" + str(self.data) + "*' } | "
                 "Measure-Object | Select-Object -ExpandProperty Count")
        result = subprocess.run(["powershell", "-NoProfile", "-Command", query], capture_output=True, text=True,
                                creationflags=subprocess.CREATE_NO_WINDOW, timeout=30)
        return int(result.stdout.strip() or 0)

    def test_enabled_voice_keeps_typing_latency(self):
        _, connection = self.ready()
        timings = {}
        for enabled in (False, True):
            if enabled:
                self.enable(connection)
            samples = []
            for _ in range(20):
                self.call(connection, "reset", commit=False)
                for char in "nihao":
                    started = time.perf_counter()
                    self.key(connection, ord(char))
                    samples.append(time.perf_counter() - started)
            timings[enabled] = statistics.median(samples)
        print(f"median key: off {timings[False] * 1000:.2f} ms, on {timings[True] * 1000:.2f} ms")
        self.assertLess(timings[True], max(timings[False] * 1.5, timings[False] + 0.002))


if __name__ == "__main__":
    unittest.main()
