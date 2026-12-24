"""The model server's unit tests — stdlib only, no model, no network.

ctranslate2 and sentencepiece are never imported: the engine is handed a stub
loader, and fetch_models.py's verification is handed bytes. Run by
scripts/models.test.sh (`python3 -I models/test_translator.py`).
"""

from __future__ import annotations

import contextlib
import hashlib
import http.client
import io
import json
import tempfile
import os
import sys
import tempfile
import threading
import unittest
import urllib.error
import urllib.request
from http.server import ThreadingHTTPServer

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import fetch_models  # noqa: E402
import server  # noqa: E402
import smoke  # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))
with open(os.path.join(HERE, "models.json"), encoding="utf-8") as fh:
    MODELS = json.load(fh)


def stub_loader(calls: list[str]):
    def load(name: str):
        calls.append(name)
        return lambda text: f"<{name}>{text}"
    return load


class FetchModels(unittest.TestCase):
    def test_lfs_file_verified_by_sha256_and_size(self) -> None:
        body = b"weights"
        spec = {"sha256": hashlib.sha256(body).hexdigest(), "size": len(body)}
        self.assertEqual(fetch_models.verify_file("m/pytorch_model.bin", body, spec), spec["sha256"])
        with self.assertRaises(fetch_models.VerifyError):
            fetch_models.verify_file("m/pytorch_model.bin", b"weightz", spec)
        with self.assertRaises(fetch_models.VerifyError):
            fetch_models.verify_file("m/pytorch_model.bin", body + b"!", {**spec, "size": len(body)})

    def test_a_file_with_no_hash_is_refused(self) -> None:
        with self.assertRaises(fetch_models.VerifyError):
            fetch_models.verify_file("m/x", b"x", {"size": 1})

    def test_a_name_that_leads_elsewhere_is_refused(self) -> None:
        for bad in ("../x", "/x", "..", ".x", "a/b", "--model", "", "a b", "a\n"):
            for models in ({bad: MODELS["models"]["opus-mt-de-en"]}, {"m": {**MODELS["models"]["opus-mt-de-en"], "files": {bad: {}}}}):
                with self.assertRaisesRegex(fetch_models.VerifyError, "no plain name"):
                    fetch_models.plan({"models": models})

    def test_the_plan_fetches_every_pinned_file_at_its_commit(self) -> None:
        plan = fetch_models.plan(MODELS)
        self.assertEqual(len(plan), sum(len(m["files"]) for m in MODELS["models"].values()))
        for name, url, f, spec in plan:
            m = MODELS["models"][name]
            self.assertEqual(url, f"https://huggingface.co/{m['repo']}/resolve/{m['revision']}/{f}")
            self.assertRegex(spec["sha256"], r"^[0-9a-f]{64}$", f"{name}/{f} is unpinned")

    def test_the_parts_hold_every_model_once(self) -> None:
        names = list(MODELS["models"])
        for m in (1, 4, 30):
            parts = [fetch_models.part_of(names, f"{n}/{m}") for n in range(1, m + 1)]
            self.assertEqual(sorted(x for p in parts for x in p), sorted(names))
        for bad in ("0/4", "5/4", "4", "a/b", ""):
            with self.assertRaises(fetch_models.VerifyError):
                fetch_models.part_of(names, bad)

    def test_the_image_holds_every_model_as_converted(self) -> None:
        sha = lambda b: hashlib.sha256(b).hexdigest()  # noqa: E731
        models = {"models": {n: {"repo": f"r/{n}", "revision": "a" * 40, "files": {"pytorch_model.bin": {"sha256": sha(n.encode())}}} for n in ("m1", "m2")}}

        def lay(root: str) -> None:
            for i, n in enumerate(("m1", "m2"), 1):
                os.makedirs(os.path.join(root, n))
                with open(os.path.join(root, n, "model.bin"), "wb") as fh:
                    fh.write(b"int8")
                with open(os.path.join(root, f"MANIFEST.{i}.sha256"), "w", encoding="utf-8") as fh:
                    fh.write(f"{sha(n.encode())}  source/{n}/pytorch_model.bin\n{sha(b'int8')}  int8/{n}/model.bin\n")

        def spoil_other(root: str) -> None:
            with open(os.path.join(root, "m1", "model.bin"), "wb") as fh:
                fh.write(b"other")

        def spoil_source(root: str) -> None:
            p = os.path.join(root, "MANIFEST.1.sha256")
            with open(p, encoding="utf-8") as fh:
                text = fh.read()
            with open(p, "w", encoding="utf-8") as fh:
                fh.write(text.replace(sha(b"m1"), sha(b"x")))

        def spoil_extra(root: str) -> None:
            with open(os.path.join(root, "m1", "more"), "wb") as fh:
                fh.write(b"x")

        with tempfile.TemporaryDirectory() as root:
            lay(root)
            fetch_models.check(models, root)
            self.assertEqual(sorted(os.listdir(root)), ["MANIFEST.sha256", "m1", "m2"])
        for spoil in (lambda r: os.remove(os.path.join(r, "MANIFEST.2.sha256")), lambda r: os.remove(os.path.join(r, "m2", "model.bin")), spoil_other, spoil_source, spoil_extra):
            with tempfile.TemporaryDirectory() as root:
                lay(root)
                spoil(root)
                with self.assertRaises(fetch_models.VerifyError):
                    fetch_models.check(models, root)

    def test_the_plan_refuses_a_branch_name_or_a_model_without_weights(self) -> None:
        bad = json.loads(json.dumps(MODELS))
        bad["models"]["opus-mt-de-en"]["revision"] = "main"
        with self.assertRaises(fetch_models.VerifyError):
            fetch_models.plan(bad)
        bad = json.loads(json.dumps(MODELS))
        del bad["models"]["opus-mt-de-pl"]["files"]["pytorch_model.bin"]
        with self.assertRaises(fetch_models.VerifyError):
            fetch_models.plan(bad)


class Downloads(unittest.TestCase):
    def tried(self, *answers) -> tuple[object, list[float], int]:
        """What patiently ends with for the answers of its tries, the waits between them, and how many were made."""
        left, waits = list(answers), []

        def get() -> bytes:
            a = left.pop(0)
            if isinstance(a, Exception):
                raise a
            return a
        with contextlib.redirect_stdout(io.StringIO()):
            try:
                end: object = fetch_models.patiently(get, "m/f", 4, 20, waits.append)
            except Exception as e:  # noqa: BLE001
                end = e
        return end, waits, len(answers) - len(left)

    def test_a_lost_connection_is_tried_again_with_growing_waits(self) -> None:
        lost = urllib.error.URLError(ConnectionResetError(104, "reset"))
        busy, short = urllib.error.HTTPError("u", 503, "busy", None, None), http.client.IncompleteRead(b"x", 9)
        self.assertEqual(self.tried(lost, busy, short, b"file"), (b"file", [20, 40, 60], 4))
        self.assertEqual(self.tried(TimeoutError(), b"file"), (b"file", [20], 2))
        self.assertEqual(self.tried(lost, lost, lost, lost, b"file"), (lost, [20, 40, 60], 4))

    def test_what_will_not_change_is_not_tried_again(self) -> None:
        for e in (urllib.error.HTTPError("u", 404, "gone", None, None), urllib.error.HTTPError("u", 401, "no", None, None), ValueError()):
            self.assertEqual(self.tried(e, b"file"), (e, [], 1))

    def test_a_wrong_hash_is_fetched_once_and_stops_the_build(self) -> None:
        asked = []
        real = fetch_models.fetch
        fetch_models.fetch = lambda url: asked.append(url) or b"not the file"
        try:
            with tempfile.TemporaryDirectory() as d, contextlib.redirect_stdout(io.StringIO()):
                one = {"models": {"opus-mt-de-en": MODELS["models"]["opus-mt-de-en"]}}
                with self.assertRaises(fetch_models.VerifyError):
                    fetch_models.build(one, d, "1/1")
        finally:
            fetch_models.fetch = real
        self.assertEqual(len(asked), 1)

    def test_the_settings_have_limits(self) -> None:
        try:
            for text, want in (("", 5), ("1", 1), ("10", 10)):
                os.environ["FETCH_TRIES"] = text
                self.assertEqual(fetch_models.setting("FETCH_TRIES", 5, 1, 10), want)
            for text in ("0", "11", "-1", "2.5", "many"):
                os.environ["FETCH_TRIES"] = text
                with self.assertRaises(SystemExit):
                    fetch_models.setting("FETCH_TRIES", 5, 1, 10)
        finally:
            del os.environ["FETCH_TRIES"]


class Smoke(unittest.TestCase):
    """The smoke against made-up models: each loses the placeholders of the forms it is given."""

    def run_route(self, steps: list[str], loses, silent=lambda model, text: False) -> tuple[bool, str, list[str]]:
        asked: list[str] = []

        def translate(model: str, text: str):
            asked.append(f"{model} {text}")
            if silent(model, text):
                return None, 0.1, "status 500"
            return ("nothing" if loses(model, text) else text), 0.1, ""
        real, smoke.translate = smoke.translate, translate
        out = io.StringIO()
        try:
            with contextlib.redirect_stdout(out):
                passed = smoke.route("hr", steps)
        finally:
            smoke.translate = real
        return passed, out.getvalue(), asked

    def test_every_form_brings_the_sentences_back_unchanged(self) -> None:
        for form in smoke.FORMS:
            for s in smoke.SENTENCES:
                self.assertEqual(smoke.read(form, smoke.write(form, s)), s)
        self.assertEqual(smoke.write("x", "[1] und [12]"), "X1 und X12")

    def test_a_model_that_loses_brackets_is_asked_in_the_next_form_as_the_service_does(self) -> None:
        passed, out, asked = self.run_route(["m"], lambda model, text: "[4]" in text)
        self.assertTrue(passed, out)
        self.assertIn("placeholders kept 8/8 (100%; curly 3, brackets 5)", out)
        self.assertEqual(asked[0:2], ["m " + smoke.SENTENCES[0], "m " + smoke.write("curly", smoke.SENTENCES[0])])
        self.assertEqual(len(asked), 8 + 3)

    def test_below_the_limit_the_route_fails_and_one_line_names_the_sentences_and_the_model(self) -> None:
        def loses(model: str, text: str) -> bool:
            return model == "b" and ("Stau" in text or "Unfall" in text)
        passed, out, _ = self.run_route(["a", "b"], loses)
        self.assertFalse(passed)
        self.assertIn("kept 6/8 (75%", out)
        self.assertIn("✗ hr: sentence 1 placeholders lost by b in every form; sentence 4 placeholders lost by b in every form\n", out)
        passed, out, _ = self.run_route(["b"], lambda model, text: "Stau" in text)
        self.assertTrue(passed)
        self.assertIn("· hr: sentence 4 placeholders lost by b in every form\n", out)

    def test_a_sentence_without_an_answer_fails_the_route(self) -> None:
        passed, out, _ = self.run_route(["a", "b"], lambda *_: False, lambda model, text: model == "a" and "Stau" in text)
        self.assertFalse(passed)
        self.assertIn("7/8 answered, placeholders kept 7/7 (100%", out)
        self.assertIn("✗ hr: sentence 4 not answered by a (status 500)\n", out)


class EngineTests(unittest.TestCase):
    def setUp(self) -> None:
        self.calls: list[str] = []
        self.known = server.versions(MODELS)
        self.engine = server.Engine(self.known, stub_loader(self.calls), max_loaded=2, queue_max=3)

    def drain(self) -> None:
        while self.engine.step(block=False):
            pass

    def test_versions_are_name_at_rev12(self) -> None:
        self.assertEqual(self.known["opus-mt-de-en"], "opus-mt-de-en@1a922f3b32a8")
        self.assertEqual(len(self.known), 21)

    def test_a_cold_model_answers_loading_and_loads_in_the_background(self) -> None:
        status, body, done, _ = self.engine.submit("opus-mt-de-en", "[1] gesperrt")
        self.assertEqual((status, body, done), (503, {"error": "loading"}, None))
        self.assertEqual(self.engine.submit("opus-mt-de-en", "x")[0], 503)
        self.drain()
        self.assertEqual(self.calls, ["opus-mt-de-en"])  # loaded once, not once per request
        status, _, done, box = self.engine.submit("opus-mt-de-en", "[1] gesperrt")
        self.assertEqual(status, 200)
        self.drain()
        assert done is not None and box is not None
        self.assertTrue(done.is_set())
        self.assertEqual(box["text"], "<opus-mt-de-en>[1] gesperrt")

    def test_at_most_two_models_loaded_least_recently_used_evicted(self) -> None:
        for name in ("opus-mt-de-en", "opus-mt-de-pl"):
            self.engine.request_load(name)
            self.drain()
        self.engine.submit("opus-mt-de-en", "x")  # de-en used: de-pl is now the least recent
        self.drain()
        self.engine.request_load("opus-mt-de-nl")
        self.drain()
        self.assertEqual(list(self.engine.loaded), ["opus-mt-de-en", "opus-mt-de-nl"])

    def test_an_eviction_hands_the_memory_back_and_a_load_without_one_does_not(self) -> None:
        # Measured: glibc kept every evicted model's heap, so the process sat at its historical peak.
        order: list[str] = []
        loader = stub_loader(order)
        engine = server.Engine(self.known, loader, max_loaded=2, queue_max=4, release=lambda: order.append("release"))
        for name in ("opus-mt-de-en", "opus-mt-de-pl"):
            engine.request_load(name)
            while engine.step(block=False):
                pass
        self.assertEqual(order, ["opus-mt-de-en", "opus-mt-de-pl"])  # two fit: nothing evicted, nothing released
        engine.request_load("opus-mt-de-nl")
        while engine.step(block=False):
            pass
        # Released AFTER the eviction and BEFORE the next model is read, so the two never stand together.
        self.assertEqual(order, ["opus-mt-de-en", "opus-mt-de-pl", "release", "opus-mt-de-nl"])
        self.assertEqual(list(engine.loaded), ["opus-mt-de-pl", "opus-mt-de-nl"])

    def test_trim_heap_never_raises(self) -> None:
        server.trim_heap()

    def test_drop_file_cache_advises_every_file_once_and_reads_none(self) -> None:
        import tempfile

        with tempfile.TemporaryDirectory() as d:
            os.makedirs(os.path.join(d, "sub"))
            for rel in ("model.bin", "source.spm", os.path.join("sub", "x")):
                with open(os.path.join(d, rel), "wb") as fh:
                    fh.write(b"weights")
            n = server.drop_file_cache(d)
            # Linux (the image) advises all three; a platform without posix_fadvise advises none and says so.
            self.assertEqual(n, 3 if hasattr(os, "posix_fadvise") else 0)
            self.assertEqual(server.drop_file_cache(os.path.join(d, "absent")), 0)

    def test_a_full_queue_is_busy_at_once(self) -> None:
        self.engine.request_load("opus-mt-de-en")
        self.drain()
        for i in range(3):
            self.assertEqual(self.engine.submit("opus-mt-de-en", f"x{i}")[0], 200)
        self.assertEqual(self.engine.submit("opus-mt-de-en", "x3")[:2], (503, {"error": "busy"}))

    def test_the_same_sentence_asked_twice_joins_the_job_in_flight(self) -> None:
        # A second ask of a sentence still being translated is not a second job (nor a busy queue).
        self.engine.request_load("opus-mt-de-en")
        self.drain()
        first = self.engine.submit("opus-mt-de-en", "[1] gesperrt")
        second = self.engine.submit("opus-mt-de-en", "[1] gesperrt")
        self.assertEqual(self.engine.jobs.qsize(), 1)
        self.assertIs(first[2], second[2])
        self.drain()
        self.assertTrue(first[2] is not None and first[2].is_set())

    def test_an_answer_made_after_the_asker_left_is_served_at_once_on_the_next_ask(self) -> None:
        # The client hung up at 1.8 s, the answer went into a closed socket and was lost.
        self.engine.request_load("opus-mt-de-en")
        self.drain()
        self.engine.submit("opus-mt-de-en", "[1] gesperrt")
        self.drain()  # nobody waits for it any more
        self.assertEqual(self.engine.submit("opus-mt-de-en", "[1] gesperrt"), (200, {"model": "opus-mt-de-en@1a922f3b32a8", "text": "<opus-mt-de-en>[1] gesperrt"}, None, None))
        self.assertEqual(self.engine.inflight, {})

    def test_kept_answers_are_bounded_oldest_first_and_a_failure_is_not_kept(self) -> None:
        e = server.Engine(self.known, stub_loader([]), queue_max=8, done_max=2)
        e.request_load("opus-mt-de-en")
        while e.step(block=False):
            pass
        for t in ("a", "b", "c"):
            e.submit("opus-mt-de-en", t)
        while e.step(block=False):
            pass
        self.assertEqual(list(e.done), [("opus-mt-de-en", "b"), ("opus-mt-de-en", "c")])

        def failing(name: str):
            def fn(text: str) -> str:
                raise RuntimeError("bad")
            return fn
        f = server.Engine(self.known, failing)
        f.request_load("opus-mt-de-en")
        while f.step(block=False):
            pass
        f.submit("opus-mt-de-en", "a")
        while f.step(block=False):
            pass
        self.assertEqual((dict(f.done), f.inflight), ({}, {}))

    def test_the_smoke_refuses_another_ctranslate2(self) -> None:
        for version, machine in (("4.5.0+cpu.mkl.1", "x86_64"), ("4.5.0+cpu.onednn.2", "x86_64"), ("4.5.0+cpu.ruy.1", "aarch64")):
            self.assertEqual(smoke.engine_fault(version, machine), "")
        for version, machine in (("4.5.0", "x86_64"), ("4.5.0", "aarch64"), ("4.5.0+cpu.mkl.1", "aarch64"), ("4.5.0+cpu.ruy.1", "x86_64"), ("4.5.0+cpu.ruy.1", "riscv64")):
            self.assertIn("is not one that", smoke.engine_fault(version, machine))

    def test_the_smoke_drives_every_page_language_by_the_routes_rule(self) -> None:
        r = smoke.routes(MODELS)
        self.assertEqual(len(r), 21)
        self.assertEqual(r["fr"], ["opus-mt-de-fr"])
        self.assertEqual(r["sr"], ["opus-mt-de-en", "opus-mt-en-zls"])
        self.assertEqual(r["tr"], ["opus-mt-de-en", "opus-mt-tc-big-en-tr"])

    def test_target_tokens_come_from_models_json_and_lead_every_sentence(self) -> None:
        self.assertEqual(server.target_tokens(MODELS), {"opus-mt-en-zls": ">>srp_Cyrl<<", "opus-mt-tc-big-en-pt": ">>por<<", "opus-mt-tc-big-en-lv": ">>lav<<"})

    def test_unknown_model_and_bad_text_are_refused(self) -> None:
        self.assertEqual(self.engine.submit("opus-mt-de-xx", "x")[0], 404)
        self.assertEqual(self.engine.submit("opus-mt-de-en", "  ")[0], 400)
        self.assertEqual(self.engine.submit("opus-mt-de-en", "x" * (server.MAX_TEXT + 1))[0], 400)

    def test_a_model_that_will_not_load_leaves_the_service_alive(self) -> None:
        def broken(name: str):
            raise RuntimeError("no such file")
        e = server.Engine(self.known, broken)
        e.request_load("opus-mt-de-en")
        while e.step(block=False):
            pass
        self.assertEqual(e.errors, 1)
        self.assertEqual(e.loading, set())  # it may be asked to load again
        self.assertEqual(e.submit("opus-mt-de-en", "x")[0], 503)


class HttpTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.calls: list[str] = []
        cls.engine = server.Engine(server.versions(MODELS), stub_loader(cls.calls))
        threading.Thread(target=cls.engine.run_forever, daemon=True).start()
        cls.srv = ThreadingHTTPServer(("127.0.0.1", 0), server.make_handler(cls.engine, wait_s=1.0))
        threading.Thread(target=cls.srv.serve_forever, daemon=True).start()
        cls.url = f"http://127.0.0.1:{cls.srv.server_address[1]}"

    @classmethod
    def tearDownClass(cls) -> None:
        cls.srv.shutdown()

    def post(self, body: bytes) -> tuple[int, dict]:
        req = urllib.request.Request(f"{self.url}/translate", data=body, headers={"Content-Type": "application/json"})
        try:
            with urllib.request.urlopen(req, timeout=2) as r:
                return r.status, json.loads(r.read())
        except urllib.error.HTTPError as e:
            return e.code, json.loads(e.read() or b"{}")

    def test_translate_round_trip_with_the_version_the_cache_key_carries(self) -> None:
        body = json.dumps({"model": "opus-mt-de-pl", "text": "[1] gesperrt"}).encode()
        self.assertEqual(self.post(body), (503, {"error": "loading"}))
        for _ in range(100):
            status, out = self.post(body)
            if status == 200:
                break
            threading.Event().wait(0.01)
        self.assertEqual((status, out), (200, {"model": "opus-mt-de-pl@039c47d0cb75", "text": "<opus-mt-de-pl>[1] gesperrt"}))

    def test_a_slow_answer_is_202_pending_then_200_when_asked_again(self) -> None:
        release = threading.Event()

        def slow(name: str):
            def fn(text: str) -> str:
                release.wait(2)
                return f"<{name}>{text}"
            return fn
        engine = server.Engine(server.versions(MODELS), slow)
        threading.Thread(target=engine.run_forever, daemon=True).start()
        engine.request_load("opus-mt-de-nl")
        srv = ThreadingHTTPServer(("127.0.0.1", 0), server.make_handler(engine, wait_s=0.1))
        threading.Thread(target=srv.serve_forever, daemon=True).start()
        try:
            url = f"http://127.0.0.1:{srv.server_address[1]}/translate"
            body = json.dumps({"model": "opus-mt-de-nl", "text": "[1] gesperrt"}).encode()

            def post() -> tuple[int, dict]:
                req = urllib.request.Request(url, data=body, headers={"Content-Type": "application/json"})
                with urllib.request.urlopen(req, timeout=2) as r:
                    return r.status, json.loads(r.read())
            for _ in range(100):
                if "opus-mt-de-nl" in engine.loaded:
                    break
                threading.Event().wait(0.01)
            self.assertEqual(post(), (202, {"status": "pending"}))
            release.set()
            for _ in range(100):
                if engine.done:
                    break
                threading.Event().wait(0.01)
            self.assertEqual(post(), (200, {"model": "opus-mt-de-nl@cff6d195ed07", "text": "<opus-mt-de-nl>[1] gesperrt"}))
        finally:
            release.set()
            srv.shutdown()

    def test_malformed_requests_are_400_and_health_answers(self) -> None:
        self.assertEqual(self.post(b"not json")[0], 400)
        self.assertEqual(self.post(json.dumps({"text": "x"}).encode())[0], 400)
        self.assertEqual(self.post(json.dumps({"model": 1, "text": "x"}).encode())[0], 400)
        with urllib.request.urlopen(f"{self.url}/healthz", timeout=2) as r:
            self.assertEqual(json.loads(r.read())["status"], "ok")


if __name__ == "__main__":
    unittest.main(verbosity=2)
