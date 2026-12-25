"""The model server's real-model smoke, run inside its running container:

    docker exec <container> python /app/smoke.py

It asks the running service (127.0.0.1:8793 inside its own container) to translate a fixed set of MASKED German message
sentences along every route viafrei-translator uses (en, pl, nl directly; ru and
tr through English), and prints:

  * per route: how many answers came back; how many kept every placeholder exactly
    once each, and in which form. As the service does (translation.Forms), it asks
    in brackets ([1], [2], …) first and in the next form only when a model lost or
    doubled one, or found no end of its answer (422 answer_too_long): some models do so
    with brackets in a quarter of the sentences. The
    service refuses only a sentence that no form carried. Then the median and worst
    latency of the last call, once the model is loaded;
  * for each sentence that failed, on one line: the route, the sentence's number,
    the model and what went wrong;
  * one sample line per route, so a person can read the quality;
  * whether a sentence longer than a model reads comes back with every one of its
    parts, and one with no place to cut it is refused (422 too_long): one model out
    of German and one out of English;
  * the CTranslate2 it runs on, which must be one that ctranslate2/ builds for this
    platform, with the licence texts in its metadata: never the published wheel;
  * the image's MANIFEST.sha256: the sha256 of every verified source file and
    every converted file — what this container actually runs.

Exit 0 when every route answered or refused every sentence, in each at least MIN_SURVIVAL
of the sentences came back with their placeholders (a refused one counts as lost), at most
REFUSED_MAX were refused on all routes together, and the CTranslate2 is the right one; 1 otherwise; 2 when the service never became ready. It
writes nothing anywhere; no message text of ours is involved, the sentences are
below.
"""

from __future__ import annotations

import json
import platform
import re
import statistics
import sys
import time
import urllib.error
import urllib.request
from importlib import metadata

from server import MODELS_JSON  # one path to the manifest, the server's

URL = "http://127.0.0.1:8793"
MIN_SURVIVAL = 0.8
# The sentences whose answers found no end in any form, on all routes together (21 routes of 8 sentences): with
# MIN_SURVIVAL one a route may be refused, and this many are no accident of one model any more.
REFUSED_MAX = 4
ENDLESS = "status 422 answer_too_long"
READY_S = 240
# What ctranslate2/ builds; its name is part of the version ("4.5.0+cpu.mkl.1").
BUILT = ("mkl", "onednn")

SENTENCES = [
    "[1] Richtung [2] zwischen [3] und [4] Unfall, ein Fahrstreifen gesperrt.",
    "Die Fahrbahn ist wegen Bauarbeiten bis [1] voll gesperrt, eine Umleitung über [2] ist eingerichtet.",
    "Gefahr durch Gegenstände auf der Fahrbahn bei [1], bitte fahren Sie vorsichtig.",
    "Stau auf [1] km zwischen [2] und [3], Zeitverlust etwa [4] Minuten.",
    "Die Einfahrt [1] ist in Richtung [2] gesperrt.",
    "Wegen einer Veranstaltung ist die [1] am [2] von [3] bis [4] gesperrt.",
    "Glätte zwischen [1] und [2], Räumfahrzeuge sind im Einsatz.",
    "Baustelle in Höhe [1], der Verkehr wird einspurig an der Arbeitsstelle vorbeigeführt.",
]


def routes(models_json: dict) -> dict[str, list[str]]:
    """Every page language's steps, by the rule the Go service's Routes follow: German → the language
    directly where a de→X model is pinned, else German → English → the language
    (internal/domain/translation, TestTheModelServerServesTheServicesModels)."""
    m = models_json["models"]
    direct = {x["tgt"]: n for n, x in m.items() if x["src"] == "de"}
    out = {tgt: [n] for tgt, n in direct.items()}
    for n, x in m.items():
        if x["src"] == "en" and x["tgt"] not in direct:
            out[x["tgt"]] = [direct["en"], n]
    return dict(sorted(out.items()))


PH = re.compile(r"\[(\d+)\]")
# The service's placeholder forms in its order, each as it writes the placeholder 1 and how it reads one back.
# TestTheSmokeAsksInTheServicesForms holds them to translation.Forms.
FORMS = {
    "brackets": ("[1]", r"\[\s*(\d{1,3})\s*\]"),
    "curly": ("{1}", r"\{\s*(\d{1,3})\s*\}"),
    "x": ("X1", r"\bX(\d{1,3})\b"),
    "hash": ("#1", r"#\s*(\d{1,3})\b"),
}


def post(model: str, text: str) -> tuple[int, dict, float]:
    body = json.dumps({"model": model, "text": text}).encode()
    req = urllib.request.Request(f"{URL}/translate", data=body, headers={"Content-Type": "application/json"})
    t0 = time.monotonic()
    try:
        with urllib.request.urlopen(req, timeout=30) as r:  # noqa: S310 — loopback
            return r.status, json.loads(r.read()), time.monotonic() - t0
    except urllib.error.HTTPError as e:
        try:
            said = json.loads(e.read())
        except ValueError:
            said = {}
        return e.code, said, time.monotonic() - t0


def translate(model: str, text: str) -> tuple[str | None, float, str]:
    """The answer, the time from when the model was there until it, and why there is none. Retries while the model
    loads (503 loading) or the sentence is still being translated (202 pending)."""
    start = time.monotonic()
    deadline = start + READY_S
    while True:
        status, body, _ = post(model, text)
        now = time.monotonic()
        if status == 200:
            return body.get("text"), now - start, ""
        if status not in (202, 503) or now > deadline:
            return None, now - start, f"status {status}" + (f" {body['error']}" if body.get("error") else "")
        time.sleep(2 if status == 503 else 0.2)
        if status == 503:
            start = time.monotonic()


def intact(out: str, n: int) -> bool:
    found = PH.findall(out)
    return sorted(found) == [str(i) for i in range(1, n + 1)]


def write(form: str, text: str) -> str:
    """The bracket placeholders of text, written in the form."""
    return PH.sub(lambda m: FORMS[form][0].replace("1", m.group(1)), text)


def read(form: str, text: str) -> str:
    """The form's placeholders in an answer, back in brackets."""
    return re.sub(FORMS[form][1], lambda m: f"[{int(m.group(1))}]", text)


REFUSED = "refused by"


def along(steps: list[str], sentence: str) -> tuple[str | None, str, str, float]:
    """One sentence along a route as the service sends it: in each step the forms in turn, until one keeps every
    placeholder and ends. The text (None for no answer), the way that carried it ("" for none), what went wrong and in
    which model, and the time of the route's last call."""
    n, text, way, took = len(PH.findall(sentence)), sentence, next(iter(FORMS)), 0.0
    for step in steps:
        said = None
        for form in FORMS:
            out, took, why = translate(step, write(form, text))
            if why == ENDLESS:
                continue
            if out is None:
                return None, "", f"not answered by {step} ({why})", took
            said = out = read(form, out)
            if intact(out, n):
                break
        else:
            return said, "", f"placeholders lost by {step} in every form" if said is not None else f"{REFUSED} {step}: its answer has no end in any form", took
        text, way = out, form if form != next(iter(FORMS)) else way
    return text, way, "", took


def route(lang: str, steps: list[str]) -> tuple[bool, int]:
    """Prints what one route did; whether it passed, and how many sentences it refused."""
    ways: dict[str, int] = {}
    wrong: list[str] = []
    answered, refused, lat, sample = 0, 0, [], ""
    for i, s in enumerate(SENTENCES, 1):
        text, way, why, took = along(steps, s)
        if why:
            wrong.append(f"sentence {i} {why}")
        if text is None:
            refused += why.startswith(REFUSED)
            continue
        answered += 1
        lat.append(took)
        if way:
            ways[way] = ways.get(way, 0) + 1
            sample = sample or f"{s}\n      → {text}"
    kept = sum(ways.values())
    rate = kept / len(SENTENCES)
    med, worst = (statistics.median(lat) * 1000, max(lat) * 1000) if lat else (float("nan"), float("nan"))
    print(f"{lang}: {answered}/{len(SENTENCES)} answered, {refused} refused, placeholders kept {kept}/{len(SENTENCES)} ({rate:.0%}; "
          + ", ".join(f"{w} {c}" for w, c in ways.items()) + f"), latency median {med:.0f} ms, worst {worst:.0f} ms")
    if sample:
        print(f"   e.g. {sample}")
    passed = answered + refused == len(SENTENCES) and rate >= MIN_SURVIVAL
    if wrong:
        print(f"{'·' if passed else '✗'} {lang}: " + "; ".join(wrong))
    return passed, refused


def refusals_fault(refused: dict[str, int]) -> str:
    """What is wrong with the sentences refused on all routes together; empty when they are few enough."""
    n = sum(refused.values())
    if n <= REFUSED_MAX:
        return ""
    return f"{n} sentences refused, more than {REFUSED_MAX}: " + ", ".join(f"{lang} {k}" for lang, k in refused.items() if k)


# More pieces than the server gives a model at once, within its 2000 characters: 40 parts, each with a number of its own,
# in the two languages the models translate from; and a text with no place to cut it.
NUMBERS = range(101, 141)
LONG = {
    "de": "; ".join(f"Linie {n} fährt nicht, die Straße ist gesperrt" for n in NUMBERS) + ".",
    "en": "; ".join(f"Line {n} does not run, the road is closed" for n in NUMBERS) + ".",
}
UNCUT = "a b " * 499


def parts_missing(lost: list[int]) -> bool:
    """Whether the numbers that did not come back are a part of the sentence and no slip of the model: the first or the
    last, three in a row, or five in all."""
    return bool({NUMBERS[0], NUMBERS[-1]} & set(lost)) or len(lost) >= 5 or any({n + 1, n + 2} <= set(lost) for n in lost)


def long_fault(model: str, src: str) -> str:
    """What is wrong with how the server takes a sentence longer than the model reads; empty when nothing is."""
    text, _, why = translate(model, LONG[src])
    if text is None:
        return f"{model}: a long sentence was not answered ({why})"
    lost = [n for n in NUMBERS if not re.search(rf"\b{n}\b", text)]
    named = f"{model}: a long sentence came back without its parts {', '.join(map(str, lost))}"
    if parts_missing(lost):
        return named
    if lost:
        print(f"· {named}: a model may drop one of many alike")
    if (why := translate(model, UNCUT)[2]) != "status 422 too_long":
        return f"{model}: a long sentence with no place to cut it was not refused as too long ({why or 'translated'})"
    return ""


def engine_fault(version: str) -> str:
    """Why this CTranslate2 must not be in the image; empty when it may."""
    built = re.fullmatch(r"[0-9.]+\+cpu\.([a-z]+)\.[0-9]+", version)
    if built and built.group(1) in BUILT:
        return ""
    return f"CTranslate2 {version} is not one that ctranslate2/ builds"


def main() -> int:
    try:
        with urllib.request.urlopen(f"{URL}/healthz", timeout=5) as r:  # noqa: S310
            print("health:", r.read().decode())
    except OSError as e:
        print(f"✗ the translator does not answer on {URL}: {e}", file=sys.stderr)
        return 2
    with open(MODELS_JSON, encoding="utf-8") as fh:
        plan = routes(json.load(fh))
    engine = metadata.version("ctranslate2")
    wrong = engine_fault(engine)
    print(f"✗ {wrong}" if wrong else f"CTranslate2 {engine} on {platform.machine()}")
    through = next(steps[1] for steps in plan.values() if len(steps) == 2)
    long = [fault for fault in (long_fault(plan["en"][0], "de"), long_fault(through, "en")) if fault]
    for fault in long:
        print(f"✗ {fault}")
    ran = {lang: route(lang, steps) for lang, steps in plan.items()}
    failed = [lang for lang, (passed, _) in ran.items() if not passed]
    refused = {lang: n for lang, (_, n) in ran.items()}
    print(f"\n{sum(refused.values())} of {len(plan) * len(SENTENCES)} sentences refused, at most {REFUSED_MAX} may be")
    many = refusals_fault(refused)
    print("\nMANIFEST.sha256 (what this image runs):")
    with open("/models/MANIFEST.sha256", encoding="utf-8") as fh:
        print(fh.read().rstrip())
    if wrong:
        print("\n✗ translator smoke FAILED: the wrong CTranslate2")
    if long:
        print("\n✗ translator smoke FAILED: long sentences")
    if many:
        print(f"\n✗ translator smoke FAILED: {many}")
    print(("" if wrong or long or many else "\n✓ translator smoke passed") if not failed else f"\n✗ translator smoke FAILED for {', '.join(failed)}: "
          f"not every sentence answered, or placeholders kept below {MIN_SURVIVAL:.0%} (the ✗ lines above name the sentences)")
    return 1 if failed or wrong or long or many else 0


if __name__ == "__main__":
    sys.exit(main())
