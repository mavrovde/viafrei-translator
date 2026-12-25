"""The ViaFrei translator: Opus-MT on CTranslate2, int8, one CPU.

A small HTTP service on an internal network only (no published port). The
queue of viafrei-translator is its one client; an answer never waits for it.

  POST /translate  {"model": "<short name>", "text": "<masked sentence>"}
    200 {"model": "<name>@<rev12>", "text": "..."}   translated
    202 {"status": "pending"}                         taken, still being translated:
                                                      ask again, the answer is kept
                                                      (`Engine.done`) and served at once
    503 {"error": "loading" | "busy"}                 not now: the model is being
                                                      loaded in the background, or
                                                      the queue is full — ask later
    422 {"error": "too_long", "limit": n, "unit": "pieces" | "characters"}
                                                      no part of the text it may be cut into
                                                      is short enough for the model: it never
                                                      will be, do not ask again
    422 {"error": "answer_too_long", "limit": n, "unit": "pieces"}
                                                      the model found no end of its answer:
                                                      in these words it never will
    404 {"error": "unknown model"}                    not a model of this image
    400 {"error": "..."}                              not a request we take
  GET /healthz     200 {"status": "ok", "loaded": [...], "queued": n}

Bounds, measured with 768 MiB and one CPU:
  * at most MAX_LOADED (2) models in memory, least recently used evicted — and an
    evicted model's memory handed BACK to the system (`trim_heap`, malloc_trim):
    glibc keeps a freed heap, so without it the process sat at the peak of every
    pair it had ever held (424 MiB measured);
  * a loaded model's files dropped from the page cache (`drop_file_cache`):
    CTranslate2 copies the weights into its own memory, so the cached files were
    a second copy the container's limit counted (329 MiB of file
    cache measured);
  * ONE worker thread does every load and every translation, intra_threads 1;
  * at most QUEUE_MAX waiting jobs — beyond that a request is 503 at once;
  * a request waits at most REQUEST_WAIT_S for its job, BELOW its
    client's 1.8 s deadline, then answers 202 pending. The job is not dropped:
    its answer is kept among the last DONE_MAX (`Engine.done`), and the same
    sentence asked again joins the job in flight instead of queueing a second.
    With a longer wait the client hangs up first, the answer is written into a
    closed socket and lost, and the sentence is translated again on the next
    ask;
  * a multi-target model (`target_token` in models.json, e.g. `>>srp_Cyrl<<`)
    gets its target token before the sentence, as Opus-MT requires;
  * a text longer than MAX_TEXT characters is refused;
  * a model reads at most PIECES_MAX pieces (TRANSLATOR_PIECES_MAX) of its own
    alphabet at once. A longer sentence is cut after a semicolon, and a part
    still too long after a comma (`cut`), each part is translated, and they are
    joined as they stood. A part with no such mark is given whole while the model
    has a position for every piece, and refused, 422, when it has not;
  * an answer that fills all POSITIONS, or is more than GROWTH_MAX times as long as
    its text (TRANSLATOR_GROWTH_MAX), is not whole: it was cut off, or the model
    repeats itself without end. It is stopped there and never served. The part is
    cut smaller and asked again, and refused, 422, where it cannot be.

It reads nothing but its own image (/models, built and verified by
fetch_models.py) and writes nothing: the stored translations are its client's.
"""

from __future__ import annotations

import collections
import ctypes
import gc
import json
import os
import queue
import re
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from typing import Callable

MODELS_DIR = os.environ.get("TRANSLATOR_MODELS_DIR", "/models")
MODELS_JSON = os.environ.get("TRANSLATOR_MODELS_JSON", "/app/models.json")
PORT = int(os.environ.get("TRANSLATOR_PORT", "8793"))
MAX_LOADED = int(os.environ.get("TRANSLATOR_MAX_LOADED", "2"))
QUEUE_MAX = int(os.environ.get("TRANSLATOR_QUEUE_MAX", "32"))
REQUEST_WAIT_S = float(os.environ.get("TRANSLATOR_REQUEST_WAIT_S", "1.5"))
DONE_MAX = int(os.environ.get("TRANSLATOR_DONE_MAX", "512"))
PRELOAD = os.environ.get("TRANSLATOR_PRELOAD", "opus-mt-de-en")
MAX_TEXT = 2000
MAX_BODY = 16 * 1024
# The models have 512 positions; a longer input stops them.
POSITIONS = 512


def whole(name: str, default: int, least: int, most: int) -> int:
    """The whole number the variable holds, within its bounds; the server does not start with another."""
    raw = os.environ.get(name, str(default))
    if not re.fullmatch(r"[0-9]{1,9}", raw) or not least <= int(raw) <= most:
        raise SystemExit(f"{name}: {raw!r} is not a whole number from {least} to {most}")
    return int(raw)


# Far below the positions: real models leave clauses out long before these are full. Of three texts of 32 or 40 numbered
# clauses opus-mt-tc-big-en-lv kept every one at 32, 48 and 64 pieces, lost 3 of 32 at 96, 6 of 40 at 128 and 24 of 40 at
# 256; opus-mt-de-hu lost its first at 192, opus-mt-de-en none at 256. Of 15,650 German sentences 4 in 100 have more than 64.
PIECES_MAX = whole("TRANSLATOR_PIECES_MAX", 64, 16, POSITIONS)
# Of 153,160 stored translations 9 were more than 4 times as long as their text, and none of the 9 was right.
GROWTH_MAX = whole("TRANSLATOR_GROWTH_MAX", 4, 2, 32)

Translate = Callable[[str], str]
Loader = Callable[[str], Translate]
Release = Callable[[], None]


def drop_file_cache(path: str) -> int:
    """Advise the kernel to drop the page cache of every file under `path`; the number of files advised.

    The weights are copied into CTranslate2's own memory at load (RssFile stays ~26 MB), so the cached model files are
    a duplicate the container's memory limit counts. POSIX_FADV_DONTNEED drops clean pages; a platform without
    posix_fadvise (macOS) advises nothing and says 0.
    """
    advise = getattr(os, "posix_fadvise", None)
    flag = getattr(os, "POSIX_FADV_DONTNEED", None)
    if advise is None or flag is None:
        return 0
    n = 0
    for root, _dirs, files in os.walk(path):
        for f in files:
            try:
                fd = os.open(os.path.join(root, f), os.O_RDONLY)
            except OSError:
                continue
            try:
                advise(fd, 0, 0, flag)
                n += 1
            except OSError:
                pass
            finally:
                os.close(fd)
    return n


def trim_heap() -> None:
    """Hand freed heap back to the system (glibc malloc_trim); a no-op where there is no glibc."""
    try:
        ctypes.CDLL("libc.so.6").malloc_trim(0)
    except (OSError, AttributeError):
        pass


def versions(models_json: dict) -> dict[str, str]:
    """Short name → the version the cache key carries: name@<first 12 of the revision>."""
    return {name: f"{name}@{m['revision'][:12]}" for name, m in models_json["models"].items()}


def target_tokens(models_json: dict) -> dict[str, str]:
    """Short name → the `>>id<<` token a multi-target model needs before every sentence (models.json `target_token`)."""
    return {name: m["target_token"] for name, m in models_json["models"].items() if m.get("target_token")}


class TooLong(Exception):
    """A part of a sentence has more pieces than the model has positions, and holds no place to cut it."""


class AnswerTooLong(Exception):
    """The answer fills every position of the model, or is far longer than its text: it is not whole."""


# A placeholder of any form the service writes; a mark that stands for a cut; a mark a language writes in its own way.
PLACEHOLDER = re.compile(r"\[\s*\d+\s*\]|\{\s*\d+\s*\}|#\s*\d+|\bX\d+\b")
CUTS = (";", ",")
OWN_MARK = {("el", ";"): "\u00b7"}


def clauses(text: str, mark: str) -> list[str]:
    """The text cut at each `mark` a space follows, without the marks. No placeholder holds one: "1,5" and "[1]" stay whole."""
    return re.split(re.escape(mark) + r"\s+", text)


def cut(text: str, count: Callable[[str], int], limit: int, most: int, marks: tuple[str, ...] = CUTS) -> list[tuple[str, str]]:
    """The text in parts of at most `limit` pieces, each with the mark that follows it (none after the last).

    As few parts as fit: clauses that fit together stay together. A clause too long is cut at the next mark; one with no
    mark left stays whole up to `most` pieces.
    """
    if count(text) <= (limit if marks else most):
        return [(text, "")]
    if not marks:
        raise TooLong
    groups: list[str] = []
    for clause in clauses(text, marks[0]):
        if groups and count(f"{groups[-1]}{marks[0]} {clause}") <= limit:
            groups[-1] += f"{marks[0]} {clause}"
        else:
            groups.append(clause)
    parts: list[tuple[str, str]] = []
    for i, group in enumerate(groups):
        inner = cut(group, count, limit, most, marks[1:])
        if i < len(groups) - 1:
            inner[-1] = (inner[-1][0], marks[0])
        parts += inner
    return parts


def as_in(part: str, out: str) -> str:
    """The translation of a part that stands inside a sentence, without what the model added as if it were one: a full
    stop at its end, a capital at its beginning. A name or a placeholder ("A1", "X1") keeps its capital."""
    if not part.endswith("."):
        out = out.removesuffix(".")
    if part[:1].islower() and out[:1].isupper() and out[1:2].islower():
        out = out[0].lower() + out[1:]
    return out


def in_parts(text: str, count: Callable[[str], int], limit: int, most: int, one: Translate, lang: str = "") -> str:
    """`one` over the text, over its parts when it is too long, and over smaller ones when an answer does not end. The
    marks between the parts are written as `lang` writes them."""
    parts = cut(text, count, limit, most)
    if len(parts) == 1:
        try:
            return one(text)
        except AnswerTooLong:
            try:
                return in_parts(text, count, count(text) // 2, count(text) - 1, one, lang)
            except TooLong:
                raise AnswerTooLong from None
    said = ""
    for i, (part, mark) in enumerate(parts):
        out = part if not re.search(r"[^\W\d_]", PLACEHOLDER.sub("", part)) else in_parts(part, count, limit, most, one, lang).strip()
        if not out:
            return ""  # a part without a translation: the sentence has none
        if mark or i > 0:
            out = as_in(part if i > 0 else part[:1].upper() + part[1:], out)
        said += out + (OWN_MARK.get((lang, mark), mark) + " " if mark else "")
    return said


def ct2_loader(models_dir: str, tokens: dict[str, str] | None = None, langs: dict[str, str] | None = None, limit: int = PIECES_MAX, growth: int = GROWTH_MAX) -> Loader:
    """The real loader: an int8 CTranslate2 Marian model and its two SentencePiece models."""
    prefix = tokens or {}

    def load(name: str) -> Translate:
        import ctranslate2  # noqa: PLC0415 — only in the image
        import sentencepiece  # noqa: PLC0415

        path = os.path.join(models_dir, name)
        tr = ctranslate2.Translator(path, device="cpu", compute_type="int8", inter_threads=1, intra_threads=1)
        src = sentencepiece.SentencePieceProcessor(model_file=os.path.join(path, "source.spm"))
        tgt = sentencepiece.SentencePieceProcessor(model_file=os.path.join(path, "target.spm"))
        # The weights are now in CTranslate2's memory: the files' page cache is a second copy.
        drop_file_cache(path)

        lead = [prefix[name]] if name in prefix else []

        def pieces(text: str) -> list[str]:
            return lead + src.encode(text, out_type=str) + ["</s>"]

        def one(text: str) -> str:
            asked = pieces(text)
            end = min(POSITIONS, growth * len(asked) + 1)
            said = tr.translate_batch([asked], beam_size=2, max_decoding_length=end)[0].hypotheses[0]
            if len(said) >= end:
                raise AnswerTooLong
            return tgt.decode(said)

        return lambda text: in_parts(text, lambda t: len(pieces(t)), limit, POSITIONS, one, (langs or {}).get(name, ""))

    return load


class Engine:
    """The LRU of loaded models and the one worker that serves them."""

    def __init__(self, known: dict[str, str], loader: Loader, max_loaded: int = MAX_LOADED, queue_max: int = QUEUE_MAX, release: Release = trim_heap, done_max: int = DONE_MAX) -> None:
        self.known = known
        self.loader = loader
        self.release = release
        self.max_loaded = max(1, max_loaded)
        self.loaded: collections.OrderedDict[str, Translate] = collections.OrderedDict()
        self.loading: set[str] = set()
        self.jobs: queue.Queue = queue.Queue(maxsize=max(1, queue_max))
        self.lock = threading.Lock()
        self.errors = 0
        # (model, text) → the job still in flight, and the answers already made
        self.inflight: dict[tuple[str, str], tuple[threading.Event, dict]] = {}
        # (a dict: the refusal of a text too long)
        self.done: collections.OrderedDict[tuple[str, str], str | dict] = collections.OrderedDict()
        self.done_max = max(1, done_max)

    # --- the worker ------------------------------------------------------
    def _load(self, name: str) -> None:
        try:
            with self.lock:
                if name in self.loaded:
                    return
                evicted = False
                while len(self.loaded) >= self.max_loaded:
                    self.loaded.popitem(last=False)
                    evicted = True
            gc.collect()
            if evicted:
                # The evicted model's memory goes back to the system before the next one is read (measured:
                # 233 → 125 MB with one base model left, 397 → 281 MB with tc-big left).
                self.release()
            fn = self.loader(name)
            with self.lock:
                self.loaded[name] = fn
        except Exception as e:  # noqa: BLE001 — a model that will not load is reported, the service lives
            self.errors += 1
            print(json.dumps({"level": 50, "kind": "translator_load_failed", "model": name, "msg": str(e)[:300]}), file=sys.stderr, flush=True)
        finally:
            with self.lock:
                self.loading.discard(name)

    def step(self, block: bool = True, timeout: float | None = None) -> bool:
        """Run one job; False when none was waiting. The worker thread loops on it; a test calls it."""
        try:
            job = self.jobs.get(block=block, timeout=timeout)
        except queue.Empty:
            return False
        kind, name, payload = job
        if kind == "load":
            self._load(name)
        else:
            text, box, done = payload
            with self.lock:
                fn = self.loaded.get(name)
                if fn is not None:
                    self.loaded.move_to_end(name)
            try:
                box["text"] = fn(text) if fn is not None else None
            except (TooLong, AnswerTooLong) as e:
                box["refused"] = {"error": "too_long" if isinstance(e, TooLong) else "answer_too_long", "limit": POSITIONS, "unit": "pieces"}
                print(json.dumps({"level": 40, "kind": "translator_" + box["refused"]["error"], "model": name, "limit": box["refused"]["limit"], "characters": len(text)}), file=sys.stderr, flush=True)
            except Exception as e:  # noqa: BLE001
                self.errors += 1
                box["text"] = None
                print(json.dumps({"level": 50, "kind": "translator_failed", "model": name, "msg": str(e)[:300]}), file=sys.stderr, flush=True)
            out = box.get("text")
            with self.lock:
                self.inflight.pop((name, text), None)
                if "refused" in box or (isinstance(out, str) and out.strip() != ""):
                    self.done[(name, text)] = box.get("refused", out)
                    self.done.move_to_end((name, text))
                    while len(self.done) > self.done_max:
                        self.done.popitem(last=False)
            done.set()
        self.jobs.task_done()
        return True

    def run_forever(self) -> None:
        while True:
            self.step()

    # --- the requests ----------------------------------------------------
    def request_load(self, name: str) -> bool:
        """Queue a load of `name` unless it is loaded or loading; False when the queue is full."""
        with self.lock:
            if name in self.loaded or name in self.loading:
                return True
            self.loading.add(name)
        try:
            self.jobs.put_nowait(("load", name, None))
            return True
        except queue.Full:
            with self.lock:
                self.loading.discard(name)
            return False

    def submit(self, name: str, text: str) -> tuple[int, dict, threading.Event | None, dict | None]:
        """Validate and queue; (status, body) now, or (200, {}, event, box) to wait on."""
        if name not in self.known:
            return 404, {"error": "unknown model"}, None, None
        if not isinstance(text, str) or text.strip() == "":
            return 400, {"error": "text must be a text"}, None, None
        if len(text) > MAX_TEXT:
            return 422, {"error": "too_long", "limit": MAX_TEXT, "unit": "characters"}, None, None
        key = (name, text)
        with self.lock:
            if key in self.done:
                self.done.move_to_end(key)
                made = self.done[key]
                if isinstance(made, dict):
                    return 422, made, None, None
                return 200, {"model": self.known[name], "text": made}, None, None
            joined = self.inflight.get(key)
            if joined is not None:
                return 200, {}, joined[0], joined[1]
            ready = name in self.loaded
        if not ready:
            self.request_load(name)
            return 503, {"error": "loading"}, None, None
        box: dict = {}
        done = threading.Event()
        with self.lock:
            try:
                self.jobs.put_nowait(("translate", name, (text, box, done)))
            except queue.Full:
                return 503, {"error": "busy"}, None, None
            self.inflight[key] = (done, box)
        return 200, {}, done, box


def make_handler(engine: Engine, wait_s: float = REQUEST_WAIT_S) -> type[BaseHTTPRequestHandler]:
    class Handler(BaseHTTPRequestHandler):
        server_version = "viafrei-translator"
        sys_version = ""

        def _send(self, status: int, body: dict) -> None:
            raw = json.dumps(body, ensure_ascii=False).encode("utf-8")
            self.send_response(status)
            self.send_header("Content-Type", "application/json; charset=utf-8")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

        def log_message(self, format: str, *args: object) -> None:  # noqa: A002 — no access log: a text is a message, never logged
            return

        def do_GET(self) -> None:  # noqa: N802
            if self.path != "/healthz":
                self._send(404, {"error": "not found"})
                return
            with engine.lock:
                loaded = list(engine.loaded)
            self._send(200, {"status": "ok", "loaded": loaded, "queued": engine.jobs.qsize()})

        def do_POST(self) -> None:  # noqa: N802
            if self.path != "/translate":
                self._send(404, {"error": "not found"})
                return
            try:
                n = int(self.headers.get("Content-Length", "0"))
            except ValueError:
                n = -1
            if n <= 0 or n > MAX_BODY:
                self._send(400, {"error": "body"})
                return
            try:
                req = json.loads(self.rfile.read(n).decode("utf-8"))
                name, text = req["model"], req["text"]
                if not isinstance(name, str):
                    raise TypeError("model")
            except (ValueError, KeyError, TypeError):
                self._send(400, {"error": "json {model, text}"})
                return
            status, body, done, box = engine.submit(name, text)
            if done is None or box is None:
                self._send(status, body)
                return
            if not done.wait(wait_s):
                # Taken and still running: answered before the client's deadline, never into a closed socket.
                self._send(202, {"status": "pending"})
                return
            if "refused" in box:
                self._send(422, box["refused"])
                return
            out = box.get("text")
            if not isinstance(out, str) or out.strip() == "":
                self._send(500, {"error": "translation failed"})
                return
            self._send(200, {"model": engine.known[name], "text": out})

    return Handler


def main() -> int:
    with open(MODELS_JSON, encoding="utf-8") as fh:
        manifest = json.load(fh)
    known = {n: v for n, v in versions(manifest).items() if os.path.isdir(os.path.join(MODELS_DIR, n))}
    if not known:
        print(f"✗ no model of {MODELS_JSON} is under {MODELS_DIR} — the image was not built by fetch_models.py", file=sys.stderr)
        return 2
    engine = Engine(known, ct2_loader(MODELS_DIR, target_tokens(manifest), {n: m["tgt"] for n, m in manifest["models"].items()}))
    threading.Thread(target=engine.run_forever, name="translator-worker", daemon=True).start()
    for name in (p for p in PRELOAD.split(",") if p in known):
        engine.request_load(name)
    srv = ThreadingHTTPServer(("0.0.0.0", PORT), make_handler(engine))  # noqa: S104 — internal network only, no published port
    srv.daemon_threads = True
    print(json.dumps({"level": 30, "kind": "translator_ready", "port": PORT, "models": sorted(known.values())}), flush=True)
    srv.serve_forever()
    return 0


if __name__ == "__main__":
    sys.exit(main())
