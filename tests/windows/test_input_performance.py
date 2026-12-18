"""Real-server regressions for learned and imported dictionaries, without a desktop."""

import os
import json
import subprocess
import time
import unittest
from pathlib import Path

from test_update_handoff import ROOT, ServerFixture


@unittest.skipUnless(os.name == "nt", "Windows input performance")
class InputPerformanceTests(ServerFixture, unittest.TestCase):
    # As with an installed service, keep the executable path stable across launches.
    # Each process still gets private resources, writable files, mutex and pipe.
    copy_server = False

    def test_complete_english_and_radical_data_work_through_the_real_service(self):
        import shutil
        source = ROOT / ".local/data"
        for name in ("english-lookup.ftd", "english-spelling.ftd", "radical-lookup.ftd", "INPUT-TOOLS.json"):
            shutil.copyfile(source / name, self.resources / name)
        _, connection = self.ready()
        config = self.call(connection, "get_config")["config"]
        config.update(english_correction=True, english_space=True, english_gloss=True)
        self.call(connection, "set_config", config=config)
        for text, expected in [("inspiteof", "in spite of"), ("Tes", "Test"), ("conectivity", "connectivity")]:
            self.call(connection, "reset", commit=False)
            self.call(connection, "command", command="english_candidates")
            elapsed = []
            for char in text:
                started = time.perf_counter()
                frame = self.call(connection, "key", key={"keysym": ord(char), "modifiers": 0, "test": False})["frame"]
                elapsed.append(time.perf_counter() - started)
            self.assertLess(max(elapsed), 0.2, f"English query blocked an input key: {text} {elapsed}")
            self.assertIn(expected, frame["candidates"])
            self.assertTrue(frame["vertical"])
            self.assertTrue(any(frame["annotations"]))
            chosen = frame["candidates"].index(expected)
            self.assertEqual(self.call(connection, "select", index=chosen)["frame"]["commit"], expected + " ")
        self.call(connection, "reset", commit=False)
        self.call(connection, "command", command="radical_lookup")
        for char in "ririri":
            frame = self.call(connection, "key", key={"keysym": ord(char), "modifiers": 0, "test": False})["frame"]
        index = frame["candidates"].index("晶")
        self.assertIn("jīng", frame["annotations"][index])
        self.assertEqual(self.call(connection, "select", index=index)["frame"]["commit"], "晶")

    def ready(self):
        server = self.launch(self.server)
        connection = self.connect()
        deadline = time.monotonic() + 30
        while not self.call(connection, "hello", session=True, app="performance.exe")["status"]["ready"]:
            self.assertLess(time.monotonic(), deadline, "Dictionary did not become ready")
            time.sleep(0.02)
        return server, connection

    def type_word(self, connection):
        self.call(connection, "reset", commit=False)
        for char in "nihao":
            frame = self.call(connection, "key", key={"keysym": ord(char), "modifiers": 0, "test": False})["frame"]
        self.assertEqual(frame["candidates"][0], "你好")
        started = time.perf_counter()
        frame = self.call(connection, "key", key={"keysym": 32, "modifiers": 0, "test": False})["frame"]
        self.assertEqual(frame["commit"], "你好")
        return time.perf_counter() - started

    def test_symbol_options_and_pinyin_restore_through_real_service(self):
        _, connection = self.ready()
        config = self.call(connection, "get_config")["config"]
        self.assertFalse(config["symbol_input"])
        self.assertFalse(config["symbol_input_double_press"])

        def key(char):
            data = {"keysym": 0xff08 if char == "\b" else ord(char),
                    "modifiers": 1 if char == "_" or char.isupper() else 0, "test": True}
            self.call(connection, "key", key=data)
            data["test"] = False
            return self.call(connection, "key", key=data)["frame"]

        for char in "nihao":
            first = key(char)
        self.assertTrue(key("=")["has_prev"])
        self.assertEqual(key("-")["candidates"], first["candidates"])
        for double in (False, True):
            config.update(symbol_input=True, symbol_input_double_press=double)
            self.call(connection, "set_config", config=config)
            for mark in ("-", "_"):
                self.call(connection, "reset", commit=False)
                for char in "nihao":
                    first = key(char)
                if double and mark == "-":
                    self.assertEqual(key(mark)["candidates"], first["candidates"])
                self.assertEqual(key(mark)["preedit"], "nihao" + mark)
                key("4")
                key("\b")
                restored = key("\b")
                self.assertEqual(restored["mode"], "chinese")
                self.assertEqual(restored["candidates"], first["candidates"])
                self.assertEqual(key("1")["commit"], "你好")

    def test_learned_words_load_in_one_batch(self):
        (self.data / "user.tsv").write_text(
            "".join(f"ce shi\t测试{i}\t1000\n" for i in range(2500)), encoding="utf-8")
        started = time.perf_counter()
        _, connection = self.ready()
        elapsed = time.perf_counter() - started
        self.assertEqual(len(self.call(connection, "list_user_words")["user_words"]), 2500)
        self.assertLess(elapsed, 2, f"Loading 2500 learned words took {elapsed:.2f} seconds")

    def test_shipped_dictionary_resident_memory(self):
        # Exercise the packaged resources and actual server, including both language models.
        # 默认用构建脚本暂存的安装包数据（含 lexicon.ftd）；.local/data 只有文本词库，会整份载入内存。
        self.env["FREETYPE_RESOURCE_DIR"] = os.environ.get("FREETYPE_TEST_RESOURCES", str(ROOT / "windows/app/resources/data"))
        (self.data / "config.json").write_text("{}", encoding="utf-8")
        server, connection = self.ready()
        # 首次输入回归：不靠已选词热度掩盖模糊音召回、补全排序和编辑区提交缺陷。
        for editor in (False, True):
            config = self.call(connection, "get_config")["config"]
            config.update(sentence_editor=editor, sentence_editor_position="below", fuzzy=True, fuzzy_groups=65535, page_size=5)
            self.call(connection, "set_config", config=config)
            for code, expected in [("zhiding", "置顶"), ("shangping", "上屏"), ("zuiqianm", "最前面")]:
                self.call(connection, "reset", commit=False)
                for char in code:
                    # 与 TSF 一样先预判再执行，不能把预判当成学习或提交。
                    key = {"keysym": ord(char), "modifiers": 0, "test": True}
                    self.call(connection, "key", key=key)
                    key["test"] = False
                    frame = self.call(connection, "key", key=key)["frame"]
                self.assertIn(expected, frame["candidates"], (editor, code, frame["candidates"]))
                if code == "zuiqianm":
                    self.assertEqual(frame["candidates"][0], expected)
                    if editor:
                        self.assertEqual(frame["sentence"]["text"], expected)
                    self.call(connection, "key", key={"keysym": 32, "modifiers": 0, "test": True})
                    committed = self.call(connection, "key", key={"keysym": 32, "modifiers": 0, "test": False})["frame"]
                    self.assertEqual(committed.get("commit"), expected)
                    self.assertFalse(committed["preedit"])
        config.update(sentence_editor=False, fuzzy=False, page_size=7)
        self.call(connection, "set_config", config=config)
        # An exact interjection is not evidence that initials were unintended.
        # Exercise the shipped index and models, not only a dictionary without ng/hm.
        for typo in (False, True):
            config["typo_correction"] = typo
            self.call(connection, "set_config", config=config)
            for code, expected in [("ng", "那个"), ("hm", "后面"), ("n'g", "那个")]:
                self.call(connection, "reset", commit=False)
                for char in code:
                    frame = self.call(connection, "key", key={"keysym": ord(char), "modifiers": 0, "test": False})["frame"]
                self.assertIn(expected, frame["candidates"], (code, typo, frame["candidates"]))
        for _ in range(10):
            self.call(connection, "focus", active=True, before="")
            for code, expected in [("nihao", "你好"), ("zhongguo", "中国"), ("yingai", "应该"), ("shijie", "世界")]:
                self.call(connection, "reset", commit=False)
                for char in code:
                    frame = self.call(connection, "key", key={"keysym": ord(char), "modifiers": 0, "test": False})["frame"]
                self.assertEqual(frame["candidates"][0], expected)
                self.call(connection, "key", key={"keysym": 32, "modifiers": 0, "test": False})
        # Reuse this full-dictionary process to cover completion through the real pipe,
        # with both models loaded. No extra copy or second expensive startup is needed.
        for shuangpin, code, expected in [
            (False, "zhonghuarenmin", "中华人民共和国"),
            (False, "chuangqianmingyue", "床前明月光"),
            (True, "vshxrfmb", "中华人民共和国"),
        ]:
            config = self.call(connection, "get_config")["config"]
            config.update(shuangpin=shuangpin, shuangpin_scheme="xiaohe", long_word_completion=True)
            self.call(connection, "set_config", config=config)
            self.call(connection, "reset", commit=False)
            for char in code:
                started = time.perf_counter()
                frame = self.call(connection, "key", key={"keysym": ord(char), "modifiers": 0, "test": False})["frame"]
                self.assertLess(time.perf_counter() - started, 1.0, "Completion approached the TSF 1.5-second timeout")
            self.assertEqual(frame["candidates"][1], expected)
            self.assertFalse(frame["badges"][1] if frame["badges"] else "", "Completed words must display without a badge")
            commit = self.call(connection, "key", key={"keysym": ord("2"), "modifiers": 0, "test": False})["frame"]
            self.assertEqual(commit["commit"], expected)
        counters = subprocess.check_output(["powershell", "-NoProfile", "-Command",
            f"Get-Process -Id {server.pid} | Select-Object WorkingSet64,PrivateMemorySize64 | ConvertTo-Json"])
        for name, size in json.loads(counters).items():
            self.assertLess(size / 2**20, 256, f"{name} for the full dictionary: {size / 2**20:.0f} MiB")

    def test_learning_does_not_rebuild_imported_dictionary(self):
        _, connection = self.ready()
        dictionary = self.root / "extra.tsv"
        dictionary.write_text("".join(f"测{i}\tce shi\t1000\n" for i in range(300000)), encoding="utf-8")
        self.call(connection, "import_dictionary", path=str(dictionary), name="performance")
        config = self.call(connection, "get_config")["config"]
        config["page_size"] = 5
        started = time.perf_counter()
        self.call(connection, "set_config", config=config)
        self.assertLess(time.perf_counter() - started, 0.5, "Changing page size reloaded imported words")
        elapsed = [self.type_word(connection) for _ in range(4)]
        self.assertTrue(any(word["word"] == "你好" for word in self.call(connection, "list_user_words")["user_words"]))
        self.assertLess(max(elapsed), 0.15, f"Learning rebuilt the imported dictionary: {elapsed}")

    def test_dictionary_changes_keep_input_responsive(self):
        # Import, disable, enable and remove a large dictionary from the settings
        # connection while another connection keeps typing. Parsing, writing and
        # indexing belong to the background thread; the input thread only swaps.
        import threading
        self.env["FREETYPE_RESOURCE_DIR"] = str(ROOT / ".local/data")
        (self.data / "config.json").write_text("{}", encoding="utf-8")
        _, connection = self.ready()
        admin = self.connect()
        self.call(admin, "hello", session=False, app="FreeType.exe")
        dictionary = self.root / "large-import.tsv"
        dictionary.write_text("".join(f"测{i}\tce shi\t1000\n" for i in range(300000)), encoding="utf-8")
        for op, fields in [
            ("import_dictionary", {"path": str(dictionary), "name": "large"}),
            ("update_dictionary", {"name": "large", "new_name": "large", "enabled": False, "description": ""}),
            ("update_dictionary", {"name": "large", "new_name": "large", "enabled": True, "description": ""}),
            # Only the description changes: the rebuilt words match and the index stays.
            ("update_dictionary", {"name": "large", "new_name": "large", "enabled": True, "description": "same words"}),
            ("remove_dictionary", {"name": "large"}),
        ]:
            done, answer = threading.Event(), {}
            def change():
                answer["response"] = self.call(admin, op, **fields)
                done.set()
            worker = threading.Thread(target=change)
            worker.start()
            elapsed = []
            while not done.is_set() or not elapsed:
                # Every request on the typing connection counts, including the reset
                # that may be the one queued behind the settings change.
                started = time.perf_counter()
                self.call(connection, "reset", commit=False)
                elapsed.append(time.perf_counter() - started)
                for char in "nihao":
                    started = time.perf_counter()
                    for preview in (True, False):
                        self.call(connection, "key", key={"keysym": ord(char), "modifiers": 0, "test": preview})
                    elapsed.append(time.perf_counter() - started)
            worker.join()
            self.assertTrue(answer["response"]["ok"], answer)
            self.assertLess(max(elapsed), 0.2, f"{op} blocked input for {max(elapsed):.3f} seconds")
            self.call(connection, "reset", commit=False)
            for char in "ceshi":
                frame = self.call(connection, "key", key={"keysym": ord(char), "modifiers": 0, "test": False})["frame"]
            imported = any(text.startswith("测") and text[1:].isdigit() for text in frame["candidates"])
            visible = op == "import_dictionary" or fields.get("enabled") is True
            self.assertEqual(imported, visible, (op, fields, frame["candidates"][:8]))

    def test_switching_large_main_dictionary_keeps_input_responsive(self):
        # A text dictionary owns many allocations. Replacing it must not free them
        # on the input thread, even after the background loader has finished.
        dictionary = self.root / "large-main.tsv"
        with dictionary.open("w", encoding="utf-8") as stream:
            stream.write(self.complete)
            for index in range(500000):
                stream.write(f"ce shi\t测试{index}\t1\n")
        source = ROOT / ".local/data"
        self.env["FREETYPE_RESOURCE_DIR"] = str(source)
        original = str(source / "lexicon.tsv")
        (self.data / "config.json").write_text(json.dumps({
            "lexicon": original, "predict_next": True,
            "typo_correction": False, "fuzzy": False,
        }), encoding="utf-8")
        _, connection = self.ready()
        self.type_word(connection)
        config = self.call(connection, "get_config")["config"]
        # The load, activation and following keys all count; a slow status reply
        # must not hide a pause between two individually fast key requests.
        measurements = []
        for target in (str(dictionary), original):
            config["lexicon"] = target
            started = time.perf_counter()
            self.call(connection, "set_config", config=config)
            measurements.append(time.perf_counter() - started)
            deadline = time.monotonic() + 30
            finished = False
            while not finished:
                self.assertLess(time.monotonic(), deadline, "Dictionary switch never finished")
                for char in "nihao ":
                    started = time.perf_counter()
                    for preview in (True, False):
                        frame = self.call(connection, "physical_key",
                                          key={"keysym": ord(char), "modifiers": 0, "test": preview},
                                          scan=0)["frame"]
                    status = self.call(connection, "status")["status"]
                    measurements.append(time.perf_counter() - started)
                    self.assertTrue(status["ready"])
                    finished = finished or not status["lexicon_loading"]
                    if char == " ":
                        self.assertEqual(frame["commit"], "你好")
            self.type_word(connection)
        self.assertLess(max(measurements), 0.2,
                        f"Dictionary activation blocked input for {max(measurements):.3f} seconds")

    def test_learning_is_saved_while_requests_keep_arriving(self):
        _, connection = self.ready()
        self.type_word(connection)
        deadline = time.monotonic() + 32
        history = self.data / "history.tsv"
        # Windows can expose the new name before the atomic rename releases its handle.
        # Keep polling status until the first readable snapshot, within the same deadline.
        while True:
            self.call(connection, "status")
            try:
                saved = history.read_text(encoding="utf-8")
                break
            except (FileNotFoundError, PermissionError):
                if time.monotonic() >= deadline:
                    raise
            time.sleep(0.05)
        self.assertIn("你好", saved)

    def test_shutdown_keeps_unsaved_learning_available_for_retry(self):
        server, connection = self.ready()
        self.type_word(connection)
        blocked = self.data / "history.tsv"
        blocked.mkdir()
        try:
            connection.write(b'{"op":"shutdown"}\n')
            self.assertFalse(json.loads(connection.readline())["ok"])
            self.assertTrue(self.call(connection, "status")["status"]["ready"])
        finally:
            blocked.rename(self.data / "blocked-history")
        self.call(connection, "shutdown")
        self.assertEqual(server.wait(timeout=10), 0)
        self.assertIn("你好", blocked.read_text(encoding="utf-8"))

    def test_export_custom_dictionary_does_not_rebuild_query_indexes(self):
        main = Path(__file__).resolve().parents[2] / ".local/data/lexicon.tsv"
        (self.data / "config.json").write_text(json.dumps({"lexicon": str(main)}), encoding="utf-8")
        _, connection = self.ready()
        destination = self.root / "backup.json"
        started = time.perf_counter()
        self.call(connection, "export_settings", path=str(destination))
        elapsed = time.perf_counter() - started
        document = json.loads(destination.read_text(encoding="utf-8"))
        self.assertEqual(document["main_lexicon"].encode("utf-8"), main.read_bytes())
        self.assertLess(elapsed, 3, f"Backup rebuilt the full custom dictionary: {elapsed:.2f} seconds")

    def test_dictionary_word_export_keeps_real_input_responsive(self):
        import threading
        # Use the shipped compiled index, not an unoptimized debug rebuild of 3M TSV rows.
        self.env["FREETYPE_RESOURCE_DIR"] = os.environ.get("FREETYPE_TEST_RESOURCES", str(ROOT / "windows/app/resources/data"))
        (self.data / "config.json").write_text("{}", encoding="utf-8")
        _, connection = self.ready()
        admin = self.connect()
        self.call(admin, "hello", session=False, app="FreeType.exe")
        config = self.call(admin, "get_config")["config"]
        # Exercise the complete custom-chord matcher on every ordinary key while
        # a real background export competes with typing, using all six bindings.
        config.update(hotkey_mode="ctrl+alt+k", hotkey_emoji="ctrl+shift+1",
                      hotkey_punct="ctrl+shift+period", hotkey_traditional="f8",
                      hotkey_english="alt+y", hotkey_radical="alt+u",
                      symbol_input=True, symbol_input_double_press=True, autospace=False,
                      auto_pair=True, auto_pair_wrap_selection=True,
                      hidden_candidate_options=["time:%H:%M:%S", "date:%Y/%m/%d", "symbol:积分:∰"],
                      candidate_spacing={"window_x": 4, "window_y": 4, "item_x": 3, "item_y": 1})
        self.call(admin, "set_config", config=config)
        (self.data / "dicts").mkdir(exist_ok=True)
        (self.data / "dicts/导出测试.txt").write_text(
            "".join(f"测试{i}\tce shi\t1000\n" for i in range(300000)), encoding="utf-8")

        def typing_cycle():
            self.call(connection, "reset", commit=False)
            samples = []
            # 连按进入连接串，再删除符号回到拼音；预判与正式处理均计入逐键耗时。
            for char in "nihao--\b ":
                started = time.perf_counter()
                key = {"keysym": 0xff08 if char == "\b" else ord(char), "modifiers": 0, "test": True}
                self.call(connection, "key", key=key)
                key["test"] = False
                response = self.call(connection, "key", key=key)
                samples.append((time.perf_counter() - started) * 1000)
            self.assertEqual(response["frame"]["commit"], "你好")
            # 覆盖补全数字取词和辅助候选格式筛选，沿用同一个真实服务与后台导出。
            for text, expected in [("aifreeorg@2", "aifreeorg@163.com"), ("shijian1", "时间")]:
                self.call(connection, "reset", commit=False)
                for char in text:
                    started = time.perf_counter()
                    for preview in (True, False):
                        response = self.call(connection, "key", key={"keysym": ord(char), "modifiers": 0, "test": preview})
                    samples.append((time.perf_counter() - started) * 1000)
                self.assertEqual(response["frame"]["commit"], expected)
            self.call(connection, "reset", commit=False)
            started = time.perf_counter()
            for preview in (True, False):
                response = self.call(connection, "key", key={"keysym": ord('"'), "modifiers": 0, "test": preview}, before="正文")
            samples.append((time.perf_counter() - started) * 1000)
            self.assertEqual(response["frame"]["commit"], "“”")
            self.assertTrue(response["frame"]["pair_wrap_selection"])
            return samples

        for _ in range(25):
            typing_cycle()
        baseline = [value for _ in range(25) for value in typing_cycle()]
        done, responses, failures = threading.Event(), [], []
        destination = self.root / "converted-source.tsv"

        def export():
            try:
                for _ in range(3):
                    responses.append(self.call(admin, "export_dictionary_words", path=str(destination),
                        dictionaries=["导出测试"], learning=True, main_lexicon=False))
            except BaseException as error:
                failures.append(str(error))
            finally:
                done.set()

        worker = threading.Thread(target=export, daemon=True)
        worker.start()
        busy = []
        deadline = time.monotonic() + 30
        while not done.is_set() or len(busy) < 150:
            busy.extend(typing_cycle())
            self.assertLess(time.monotonic(), deadline, "后台导出未在时限内完成")
        worker.join(timeout=5)
        self.assertFalse(failures, failures)
        self.assertEqual(len(responses), 3)
        self.assertGreaterEqual(responses[0]["report"]["added"], 300000)
        self.assertTrue(destination.is_file())
        percentile = lambda rows: sorted(rows)[int((len(rows) - 1) * .95)]
        report = {"baseline": {"keys": len(baseline), "p95_ms": percentile(baseline), "max_ms": max(baseline)},
                  "exporting": {"keys": len(busy), "p95_ms": percentile(busy), "max_ms": max(busy)}, "dictionary_entries": 300000}
        if path := os.environ.get("FREETYPE_CONVERSION_PERF_REPORT"):
            Path(path).parent.mkdir(parents=True, exist_ok=True)
            Path(path).write_text(json.dumps(report, indent=2), encoding="utf-8")
        self.assertLess(max(busy), 200, report)
        self.assertLess(percentile(busy), max(20, percentile(baseline) * 3), report)
