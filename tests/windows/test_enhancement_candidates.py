"""Exercise candidate preservation through the real service and optional model."""
import json
import os
from pathlib import Path
import shutil
import time
import unittest

from test_update_handoff import ROOT, ServerFixture


def private_bytes():
    """Committed private bytes include caches even before their pages are touched."""
    import ctypes
    from ctypes import wintypes
    class Counters(ctypes.Structure):
        _fields_ = [("cb", wintypes.DWORD), ("faults", wintypes.DWORD)] + [
            (name, ctypes.c_size_t) for name in ("peak_ws", "ws", "peak_paged", "paged",
            "peak_nonpaged", "nonpaged", "pagefile", "peak_pagefile", "private")]
    kernel = ctypes.WinDLL("kernel32", use_last_error=True)
    psapi = ctypes.WinDLL("psapi", use_last_error=True)
    kernel.GetCurrentProcess.restype = wintypes.HANDLE
    psapi.GetProcessMemoryInfo.argtypes = [wintypes.HANDLE, ctypes.POINTER(Counters), wintypes.DWORD]
    counters = Counters()
    counters.cb = ctypes.sizeof(counters)
    if not psapi.GetProcessMemoryInfo(kernel.GetCurrentProcess(), ctypes.byref(counters), counters.cb):
        raise ctypes.WinError(ctypes.get_last_error())
    return counters.private


@unittest.skipUnless(os.name == "nt" and os.environ.get("FREETYPE_TEST_NOVA"), "requires the optional model")
class NativeModelMemoryTests(unittest.TestCase):
    def test_weights_do_not_duplicate_a_full_private_model_and_release_on_close(self):
        import ctypes
        dll_path = Path(os.environ.get("FREETYPE_TEST_ENHANCEMENT_DLL", ROOT / ".local/build/enhancement/FreeTypeEnhancement.dll"))
        dll = ctypes.CDLL(str(dll_path))
        dll.ft_model_load.argtypes = [ctypes.c_wchar_p, ctypes.c_int]
        dll.ft_model_load.restype = ctypes.c_void_p
        dll.ft_model_free.argtypes = [ctypes.c_void_p]
        dll.ft_model_error.restype = ctypes.c_char_p
        for variable, budget_mib in [("FREETYPE_TEST_NOVA", 180), ("FREETYPE_TEST_SUPERNOVA", 120)]:
            if not (model_path := os.environ.get(variable)):
                continue
            with self.subTest(model=variable):
                before = private_bytes()
                model = dll.ft_model_load(model_path, 2)
                self.assertTrue(model, dll.ft_model_error())
                try:
                    growth = private_bytes() - before
                    self.assertLess(growth / 2**20, budget_mib,
                                    "Weights must share file pages rather than add a private full-size copy")
                finally:
                    dll.ft_model_free(model)
                self.assertLess((private_bytes() - before) / 2**20, 16,
                                "Closing the native model must release weights and inference caches")

    def test_mapped_weights_block_writes_and_release_the_file(self):
        import ctypes
        import tempfile
        scratch = Path(os.environ.get("FREETYPE_TEST_TEMP", ROOT / "_temp/model-memory-tests"))
        scratch.mkdir(parents=True, exist_ok=True)
        work = Path(tempfile.mkdtemp(prefix="mapped-weights-", dir=scratch))
        model_path = work / "nova.gguf"
        shutil.copyfile(os.environ["FREETYPE_TEST_NOVA"], model_path)
        dll = ctypes.CDLL(str(Path(os.environ.get("FREETYPE_TEST_ENHANCEMENT_DLL",
            ROOT / ".local/build/enhancement/FreeTypeEnhancement.dll"))))
        dll.ft_model_load.argtypes = [ctypes.c_wchar_p, ctypes.c_int]
        dll.ft_model_load.restype = ctypes.c_void_p
        dll.ft_model_free.argtypes = [ctypes.c_void_p]
        for _ in range(3):
            model = dll.ft_model_load(str(model_path), 2)
            self.assertTrue(model)
            try:
                # A live weight file cannot be modified underneath the mapping.
                with self.assertRaises(PermissionError):
                    with model_path.open("r+b"):
                        pass
            finally:
                dll.ft_model_free(model)
            with model_path.open("r+b"):
                pass
        broken = work / "truncated.gguf"
        with model_path.open("rb") as file:
            broken.write_bytes(file.read(4096))
        self.assertFalse(dll.ft_model_load(str(broken), 2), "Truncated GGUF must fail without a live mapping")
        with broken.open("r+b"):
            pass


@unittest.skipUnless(os.name == "nt" and os.environ.get("FREETYPE_TEST_NOVA"), "requires the optional model")
class EnhancementCandidateTests(ServerFixture, unittest.TestCase):
    def test_model_refresh_preserves_learned_words_and_commits_the_selected_candidate(self):
        source = Path(os.environ.get("FREETYPE_TEST_RESOURCES", ROOT / "windows/app/resources/data"))
        self.env["FREETYPE_RESOURCE_DIR"] = str(source)
        dll = Path(os.environ.get("FREETYPE_TEST_ENHANCEMENT_DLL", ROOT / ".local/build/enhancement/FreeTypeEnhancement.dll"))
        shutil.copyfile(dll, self.server.parent / "FreeTypeEnhancement.dll")
        model = self.data / "enhancement"
        model.mkdir()
        shutil.copyfile(os.environ["FREETYPE_TEST_NOVA"], model / "nova-v1.gguf")
        (self.data / "config.json").write_text(json.dumps({"fuzzy": True, "fuzzy_groups": 65535,
            "sentence_editor": True, "page_size": 10, "emoji_suggest": False}), encoding="utf-8")
        self.launch(self.server)
        connection = self.connect()
        deadline = time.monotonic() + 40
        while not self.call(connection, "hello", session=True, app="model-regression.exe")["status"]["ready"]:
            self.assertLess(time.monotonic(), deadline)
            time.sleep(.02)

        def type_input(raw):
            for char in raw:
                key = {"keysym": ord(char), "modifiers": 0, "test": True}
                self.call(connection, "key", key=key)
                key["test"] = False
                frame = self.call(connection, "key", key=key)["frame"]
            return frame

        # First make an ordinary explicit selection, reproducing the learned-first
        # candidate that the old model refresh overwrote and lost completely.
        frame = type_input("zhiding")
        self.call(connection, "select", index=frame["candidates"].index("置顶"))
        self.call(connection, "set_enhancement", enabled=True)
        deadline = time.monotonic() + 40
        while True:
            status = self.call(connection, "enhancement_status")["enhancement"]
            self.assertFalse(status["error"], status)
            if status["state"] == "ready":
                break
            self.assertLess(time.monotonic(), deadline, status)
            time.sleep(.03)

        changed = False
        for context in ("我们需要", "由管理员", "按照", "把窗口"):
            for raw in ("zhiding", "zhidin", "ziding"):
                self.call(connection, "reset", commit=False)
                self.call(connection, "focus", active=True, before=context)
                frame = type_input(raw)
                before = frame["candidates"]
                deadline = time.monotonic() + 30
                while frame["enhancement_pending"]:
                    self.assertLess(time.monotonic(), deadline)
                    time.sleep(.05)
                    frame = self.call(connection, "refresh_enhancement", revision=frame["page_revision"])["frame"]
                changed |= before[0] != frame["candidates"][0]
                self.assertIn("置顶", frame["candidates"], (context, raw, before, frame["candidates"]))
                self.assertEqual(frame["candidates"].count("置顶"), 1)
                self.assertEqual(frame["sentence"]["text"], frame["candidates"][0])
        self.assertTrue(changed, "must exercise a real model replacement, not only unchanged results")
        selected = self.call(connection, "select", index=frame["candidates"].index("置顶"))["frame"]
        self.assertEqual(selected.get("commit"), "置顶")
        self.assertFalse(selected["preedit"])

    @unittest.skipUnless(os.environ.get("FREETYPE_TEST_SUPERNOVA"), "requires both official weights")
    def test_two_independent_models_rank_and_keep_typing_responsive(self):
        import hashlib
        import statistics
        self.env["FREETYPE_RESOURCE_DIR"] = str(Path(os.environ.get("FREETYPE_TEST_RESOURCES", ROOT / "windows/app/resources/data")).resolve())
        dll = Path(os.environ.get("FREETYPE_TEST_ENHANCEMENT_DLL", ROOT / ".local/build/enhancement/FreeTypeEnhancement.dll"))
        shutil.copyfile(dll, self.server.parent / dll.name)
        model_dir = self.data / "enhancement"
        (model_dir / "supernova").mkdir(parents=True)
        shutil.copyfile(os.environ["FREETYPE_TEST_NOVA"], model_dir / "nova-v1.gguf")
        supernova = Path(os.environ["FREETYPE_TEST_SUPERNOVA"])
        with supernova.open("rb") as file:
            digest = hashlib.file_digest(file, "sha256").hexdigest()
        shutil.copyfile(supernova, model_dir / "supernova" / (digest + ".gguf"))
        (model_dir / "supernova.json").write_text(json.dumps({"version":"test-release", "sha256":digest, "bytes":supernova.stat().st_size}), encoding="utf-8")
        self.launch(self.server)
        conn = self.connect()
        def call(op, **fields):
            return self.call(conn, op, **fields)
        self.wait_for(lambda: call("hello",session=True,app="dual-model-test.exe")["status"]["ready"], "engine")
        samples = [("政府不得滥用","quanli"),("变量名是 fuelTank，这里指","youxiang"),
                   ("请把公告","zhiding"),("他说过的承诺成了","shiyan"),
                   ("网站记录了今天的","fangke"),("","zhegejiekoufanhuitaimanle")]
        results = {}
        for label, nova, enhanced in [("base",False,False),("nova",True,False),("supernova",False,True),("both",True,True)]:
            for name,on in [("nova",nova),("supernova",enhanced)]:
                call("set_enhancement",model=name,enabled=on)
                self.wait_for(lambda: call("enhancement_status",model=name)["enhancement"]["state"] == ("ready" if on else "off"), name)
            durations=[]
            rows=[]
            for before,raw in samples:
                call("reset",commit=False)
                call("focus",active=True,before=before)
                for char in raw:
                    start=time.perf_counter()
                    for testing in [True,False]:
                        f=call("key",key={"keysym":ord(char),"modifiers":0,"test":testing})["frame"]
                    durations.append((time.perf_counter()-start)*1000)
                initial=f["candidates"][:]
                pending=f["enhancement_pending"]
                deadline=time.monotonic()+45
                while f["enhancement_pending"]:
                    self.assertLess(time.monotonic(),deadline)
                    time.sleep(.025)
                    f=call("refresh_enhancement",revision=f["page_revision"])["frame"]
                self.assertEqual(pending,nova or enhanced)
                for name,on in [("nova",nova),("supernova",enhanced)]:
                    state=call("enhancement_status",model=name)["enhancement"]
                    self.assertEqual(state["state"], "ready" if on else "off",state)
                rows.append([before,raw,initial[0],f["candidates"][0]])
            results[label]={"rows":rows,"key_pairs":len(durations),"median_ms":round(statistics.median(durations),3),
                            "p95_ms":round(sorted(durations)[int(.95*(len(durations)-1))],3),"max_ms":round(max(durations),3)}
            print(label,results[label],flush=True)
        self.assertNotEqual(results["both"]["rows"],results["base"]["rows"])
        self.assertTrue(any(a[-1]!=b[-1] for a,b in zip(results["nova"]["rows"],results["supernova"]["rows"])))
        if out:=os.getenv("FREETYPE_TEST_MODEL_REPORT"):
            Path(out).write_text(json.dumps(results,ensure_ascii=False,indent=2),encoding="utf-8")
