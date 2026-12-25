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
import os
import re
import sys
import tempfile
import threading
import types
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
                    fetch_models.build(one, d)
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

    def run_route(self, steps: list[str], loses, silent=lambda model, text: False, endless=lambda model, text: False) -> tuple[bool, str, list[str]]:
        asked: list[str] = []

        def translate(model: str, text: str):
            asked.append(f"{model} {text}")
            if silent(model, text):
                return None, 0.1, "status 500"
            if endless(model, text):
                return None, 0.1, "status 422 answer_too_long"
            return ("nothing" if loses(model, text) else text), 0.1, ""
        real, smoke.translate = smoke.translate, translate
        out = io.StringIO()
        try:
            with contextlib.redirect_stdout(out):
                passed, self.refused = smoke.route("hr", steps)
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
        self.assertIn("7/8 answered, 0 refused, placeholders kept 7/8 (88%", out)
        self.assertIn("✗ hr: sentence 4 not answered by a (status 500)\n", out)

    def test_an_answer_without_an_end_is_asked_in_the_next_form_as_the_service_does(self) -> None:
        passed, out, asked = self.run_route(["m"], lambda *_: False, endless=lambda model, text: "[4]" in text)
        self.assertTrue(passed, out)
        self.assertEqual((self.refused, len(asked)), (0, 8 + 3))
        self.assertIn("8/8 answered, 0 refused, placeholders kept 8/8 (100%; curly 3, brackets 5)", out)

    def test_a_refused_sentence_is_counted_named_and_as_good_as_lost(self) -> None:
        passed, out, _ = self.run_route(["a", "b"], lambda *_: False, endless=lambda model, text: model == "b" and "Stau" in text)
        self.assertTrue(passed, out)
        self.assertEqual(self.refused, 1)
        self.assertIn("7/8 answered, 1 refused, placeholders kept 7/8 (88%", out)
        self.assertIn("· hr: sentence 4 refused by b: its answer has no end in any form\n", out)
        passed, out, _ = self.run_route(["b"], lambda model, text: "Unfall" in text, endless=lambda model, text: "Stau" in text)
        self.assertFalse(passed, "one refused and one lost are two of eight")
        passed, out, _ = self.run_route(["b"], lambda *_: False, endless=lambda *_: True)
        self.assertEqual((passed, self.refused), (False, 8))

    def test_many_refusals_on_all_routes_together_fail_the_smoke(self) -> None:
        self.assertEqual(smoke.refusals_fault({"hr": 1, "hu": 1, "bg": 0, "da": 1, "lt": 1}), "")
        self.assertEqual(smoke.refusals_fault({"hr": 1, "hu": 1, "bg": 0, "da": 1, "lt": 1, "uk": 1}), "5 sentences refused, more than 4: hr 1, hu 1, da 1, lt 1, uk 1")

    def test_the_smoke_asks_for_a_long_sentence_in_both_languages_and_for_one_without_a_cut(self) -> None:
        for s in (*smoke.LONG.values(), smoke.UNCUT):
            self.assertLessEqual(len(s), server.MAX_TEXT)
            self.assertGreater(len(re.findall(r"\w+|[;,]", s)), server.PIECES_MAX)
        refused = (None, 1.0, "status 422 too_long")
        real = smoke.translate
        try:
            for src, long in smoke.LONG.items():
                whole = (long, 1.0, "")
                for said, uncut, fault in ((whole, refused, ""),
                                           ((None, 1.0, "status 500 translation failed"), refused, "not answered (status 500"),
                                           ((long.replace("120", "119").replace("122", "119"), 1.0, ""), refused, ""),
                                           ((long[:-20 - len(long) // 40], 1.0, ""), refused, "without its parts 1"),
                                           (whole, (None, 1.0, "status 500 translation failed"), "not refused as too long"),
                                           (whole, ("a", 1.0, ""), "(translated)")):
                    smoke.translate = lambda model, text, long=long, said=said, uncut=uncut: said if text == long else uncut
                    got = smoke.long_fault("m", src)
                    self.assertTrue(fault in got and bool(got) == bool(fault), got)
        finally:
            smoke.translate = real


    def test_the_smoke_forgives_a_slip_and_no_missing_part(self) -> None:
        for lost, missing in (([], False), ([102], False), ([110, 111], False), ([105, 107, 109, 111], False), ([110, 111, 113, 114], False),
                              ([101], True), ([140], True), ([110, 111, 112], True), ([105, 107, 109, 111, 113], True)):
            self.assertEqual(smoke.parts_missing(lost), missing, lost)


class LongSentences(unittest.TestCase):
    """The cut counts characters here; the pieces are the model's."""

    def said(self, text: str, limit: int, lang: str = "", one=lambda t: f"<{t}>") -> str:
        return server.in_parts(text, len, limit, 24, one, lang)

    def test_a_sentence_that_fits_is_translated_whole(self) -> None:
        self.assertEqual(self.said("Eins; zwei, drei", 16), "<Eins; zwei, drei>")

    def test_it_is_cut_at_semicolons_first_then_at_commas_in_as_few_parts_as_fit(self) -> None:
        text = "aa, bb; cc; dd, ee, ff, gg; hh"
        self.assertEqual(server.cut(text, len, 11, 11), [("aa, bb; cc", ";"), ("dd, ee, ff", ","), ("gg", ";"), ("hh", "")])
        self.assertEqual(self.said(text, 11), "<aa, bb; cc>; <dd, ee, ff>, <gg>; <hh>")
        for limit in range(2, 31):
            parts = server.cut(text, len, limit, limit)
            self.assertTrue(all(len(p) <= limit for p, _ in parts), parts)
            self.assertEqual("".join(p + (m + " " if m else "") for p, m in parts), text)

    def test_a_part_with_no_place_to_cut_refuses_the_whole(self) -> None:
        for text in ("aaaa bbbb cccc", "aa; bbbb cccc dddd; ee", "1,234567890"):
            with self.assertRaises(server.TooLong):
                server.cut(text, len, 8, 8)

    def test_a_clause_with_no_mark_stays_whole_while_the_model_has_positions(self) -> None:
        self.assertEqual(server.cut("aa; bbbb cccc, dd", len, 4, 9), [("aa", ";"), ("bbbb cccc", ","), ("dd", "")])
        with self.assertRaises(server.TooLong):
            server.cut("aa; bbbb cccc, dd", len, 4, 8)

    def test_no_placeholder_and_no_number_is_cut_in_any_form(self) -> None:
        for form in smoke.FORMS:
            ph = [smoke.write(form, f"[{i}]") for i in range(1, 31)]
            text = "; ".join(f"Sperrung {a}, Umleitung {b} 1,5 km" for a, b in zip(ph[::2], ph[1::2]))
            for limit in range(len(f"Umleitung {ph[-1]} 1,5 km"), 200, 7):
                parts = [p for p, _ in server.cut(text, len, limit, limit)]
                for p in ph:
                    self.assertEqual(sum(bool(re.search(re.escape(p) + r"(?!\d)", part)) for part in parts), 1, (form, limit, p))
                self.assertEqual(sum(part.count("1,5 km") for part in parts), 15)

    def test_what_the_model_adds_to_a_part_is_taken_back(self) -> None:
        def model(text: str) -> str:
            return f" {text[:1].upper()}{text[1:].removesuffix('.')}. "
        self.assertEqual(self.said("Straße zu; bus fährt, Tor auf.", 12, one=model), "Straße zu; bus fährt, Tor auf.")

    def test_a_name_or_a_placeholder_at_the_start_of_a_part_keeps_its_capital(self) -> None:
        for start in ("A1 closed", "X1 closed", "B", "ÖPNV closed"):
            self.assertEqual(self.said("frei; zu", 5, one=lambda t: start if t == "zu" else "free"), f"free; {start}")
        self.assertEqual(self.said("frei; zu", 5, one=lambda t: "Closed" if t == "zu" else "Free"), "Free; closed")

    def test_an_answer_without_an_end_is_never_served_and_its_part_alone_is_cut_smaller(self) -> None:
        def model(asked: list[str]):
            def one(text: str) -> str:
                asked.append(text)
                if len(text) > 8 or "loop" in text:
                    raise server.AnswerTooLong
                return f"<{text}>"
            return one
        asked: list[str] = []
        self.assertEqual(self.said("aa, bb, cc, dd; ee, ff; gesperrt", 14, one=model(asked)), "<aa, bb>, <cc, dd>; <ee, ff>; <gesperrt>")
        self.assertEqual(asked, ["aa, bb, cc, dd", "aa, bb", "cc, dd", "ee, ff", "gesperrt"])
        for text in ("loop", "aa; loop", "aa, bb, loop, cc"):
            with self.assertRaises(server.AnswerTooLong):
                self.said(text, 14, one=model([]))

    def test_a_part_of_names_alone_stays_and_one_without_an_answer_leaves_none(self) -> None:
        self.assertEqual(self.said("[1]; {2} 12; X3; #4; frei", 8), "[1]; {2} 12; X3; #4; <frei>")
        self.assertEqual(self.said("eins; zwei", 5, one=lambda t: "" if t == "zwei" else t), "")

    def test_greek_writes_the_semicolon_its_own_way(self) -> None:
        self.assertEqual(self.said("aa; bb, cc", 4, lang="el", one=str), "aa\u00b7 bb, cc")

    def test_the_loader_counts_the_models_own_pieces(self) -> None:
        asked: list[list[str]] = []

        class Translator:
            def __init__(self, *_: object, **__: object) -> None:
                pass

            def translate_batch(self, batch, beam_size: int, max_decoding_length: int):
                asked.extend(batch)
                if any(len(tokens) > 24 for tokens in batch):
                    raise RuntimeError("No position encodings are defined for positions >= 24")
                return [types.SimpleNamespace(hypotheses=[[t for t in tokens if t not in (">>por<<", "</s>")]]) for tokens in batch]

        class Pieces:
            def __init__(self, model_file: str) -> None:
                pass

            def encode(self, text: str, out_type: type) -> list[str]:
                return text.split(" ")

            def decode(self, tokens: list[str]) -> str:
                return " ".join(tokens)
        sys.modules["ctranslate2"], sys.modules["sentencepiece"] = types.SimpleNamespace(Translator=Translator), types.SimpleNamespace(SentencePieceProcessor=Pieces)
        try:
            fn = server.ct2_loader("/none", {"m": ">>por<<"}, {"m": "pt"}, limit=16)("m")
        finally:
            del sys.modules["ctranslate2"], sys.modules["sentencepiece"]
        fits, over = " ".join(["w"] * 14), " ".join(["w"] * 7) + "; " + " ".join(["w"] * 8)
        self.assertEqual((fn(fits), len(asked)), (fits, 1))  # 16 pieces with the target token and the end
        self.assertEqual((fn(over), len(asked)), (over, 3))
        real, server.POSITIONS = server.POSITIONS, 24
        try:
            self.assertEqual((fn(fits + " w" * 8), len(asked)), (fits + " w" * 8, 4))  # no mark: whole, in every position
            with self.assertRaises(server.TooLong):
                fn(fits + " w" * 9)
        finally:
            server.POSITIONS = real
        self.assertEqual(len(asked), 4)

    def test_the_loader_never_returns_an_answer_that_fills_every_position(self) -> None:
        length = [511]

        def translate_batch(batch, beam_size: int, max_decoding_length: int):
            return [types.SimpleNamespace(hypotheses=[["w"] * min(length[0], max_decoding_length)])]
        pieces = types.SimpleNamespace(encode=lambda text, out_type: text.split(" "), decode=" ".join)
        sys.modules["ctranslate2"] = types.SimpleNamespace(Translator=lambda *_, **__: types.SimpleNamespace(translate_batch=translate_batch))
        sys.modules["sentencepiece"] = types.SimpleNamespace(SentencePieceProcessor=lambda model_file: pieces)
        try:
            fn = server.ct2_loader("/none")("m")
        finally:
            del sys.modules["ctranslate2"], sys.modules["sentencepiece"]
        long = "w " * 200
        self.assertEqual(len(fn(long).split(" ")), 511)
        for text, n in ((long, 512), (long, 900), ("a", 9), ("a", 400)):
            length[0] = n
            with self.assertRaises(server.AnswerTooLong):
                fn(text)
        length[0] = 8  # four times the piece and the end
        self.assertEqual(len(fn("a").split(" ")), 8)

    def test_the_limit_is_a_setting_with_bounds(self) -> None:
        name = "TRANSLATOR_PIECES_MAX"
        self.assertEqual((server.PIECES_MAX, server.GROWTH_MAX), (64, 4))
        try:
            for text, want in (("16", 16), ("512", 512)):
                os.environ[name] = text
                self.assertEqual(server.whole(name, 512, 16, 512), want)
            for text in ("", "15", "513", "-1", "2.5", "many"):
                os.environ[name] = text
                with self.assertRaisesRegex(SystemExit, name):
                    server.whole(name, 512, 16, 512)
        finally:
            del os.environ[name]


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
        for version in ("4.5.0+cpu.mkl.1", "4.5.0+cpu.onednn.2"):
            self.assertEqual(smoke.engine_fault(version), "")
        for version in ("4.5.0", "4.5.0+cpu.ruy.1"):
            self.assertIn("is not one that", smoke.engine_fault(version))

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
        self.assertEqual(self.engine.submit("opus-mt-de-en", 7)[0], 400)
        self.assertEqual(self.engine.submit("opus-mt-de-en", "x" * (server.MAX_TEXT + 1))[:2], (422, {"error": "too_long", "limit": server.MAX_TEXT, "unit": "characters"}))

    def test_a_text_too_long_is_refused_once_with_the_limit_and_harms_no_other(self) -> None:
        tried: list[str] = []

        def loader(name: str):
            def fn(text: str) -> str:
                tried.append(text)
                return server.in_parts(text, len, 10, 10, str.upper)
            return fn
        e = server.Engine(self.known, loader)
        e.request_load("opus-mt-de-en")
        e.step(block=False)
        for t in ("x" * 11, "kurz"):
            e.submit("opus-mt-de-en", t)
        with contextlib.redirect_stderr(io.StringIO()) as log:
            while e.step(block=False):
                pass
        refusal = (422, {"error": "too_long", "limit": 512, "unit": "pieces"}, None, None)
        self.assertEqual(e.submit("opus-mt-de-en", "x" * 11), refusal)  # kept: no job, no second try
        self.assertEqual(e.submit("opus-mt-de-en", "kurz")[1]["text"], "KURZ")
        self.assertEqual((tried, e.jobs.qsize(), e.errors), (["x" * 11, "kurz"], 0, 0))
        self.assertEqual(json.loads(log.getvalue()), {"level": 40, "kind": "translator_too_long", "model": "opus-mt-de-en", "limit": 512, "characters": 11})

    def test_an_answer_without_an_end_is_refused_and_the_refusal_kept(self) -> None:
        def loader(name: str):
            def fn(text: str) -> str:
                raise server.AnswerTooLong
            return fn
        e = server.Engine(self.known, loader)
        e.request_load("opus-mt-de-en")
        e.step(block=False)
        e.submit("opus-mt-de-en", "kurz")
        with contextlib.redirect_stderr(io.StringIO()) as log:
            e.step(block=False)
        self.assertEqual(e.submit("opus-mt-de-en", "kurz"), (422, {"error": "answer_too_long", "limit": 512, "unit": "pieces"}, None, None))
        self.assertEqual((json.loads(log.getvalue())["kind"], e.errors), ("translator_answer_too_long", 0))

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

    def test_a_text_too_long_is_422_for_the_one_who_waits_and_the_next(self) -> None:
        def loader(name: str):
            return lambda text: server.in_parts(text, len, 10, 10, str)
        engine = server.Engine(server.versions(MODELS), loader)
        engine.request_load("opus-mt-de-nl")
        engine.step()
        srv = ThreadingHTTPServer(("127.0.0.1", 0), server.make_handler(engine, wait_s=2))
        threading.Thread(target=srv.serve_forever, daemon=True).start()
        try:
            req = urllib.request.Request(f"http://127.0.0.1:{srv.server_address[1]}/translate", data=json.dumps({"model": "opus-mt-de-nl", "text": "x" * 11}).encode())
            with contextlib.redirect_stderr(io.StringIO()):
                threading.Thread(target=engine.run_forever, daemon=True).start()
                for _ in range(2):
                    with self.assertRaises(urllib.error.HTTPError) as got:
                        urllib.request.urlopen(req, timeout=5)
                    self.assertEqual((got.exception.code, json.loads(got.exception.read())), (422, {"error": "too_long", "limit": 512, "unit": "pieces"}))
        finally:
            srv.shutdown()

    def test_malformed_requests_are_400_and_health_answers(self) -> None:
        self.assertEqual(self.post(b"not json")[0], 400)
        self.assertEqual(self.post(json.dumps({"text": "x"}).encode())[0], 400)
        self.assertEqual(self.post(json.dumps({"model": 1, "text": "x"}).encode())[0], 400)
        with urllib.request.urlopen(f"{self.url}/healthz", timeout=2) as r:
            self.assertEqual(json.loads(r.read())["status"], "ok")


if __name__ == "__main__":
    unittest.main(verbosity=2)
