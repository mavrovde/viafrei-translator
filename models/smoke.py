"""The model server's real-model smoke, run inside its running container:

    docker exec <container> python /app/smoke.py

It asks the running service (127.0.0.1:8793 inside its own container) to translate a fixed set of MASKED German message
sentences along every route viafrei-translator uses (en, pl, nl directly; ru and
tr through English), and prints:

  * per route: how many answers came back, how many kept every placeholder
    ([1], [2], … exactly once each — viafrei-translator refuses any other answer), the
    median and worst latency of a warm call;
  * one sample line per route, so a person can read the quality;
  * the image's MANIFEST.sha256: the sha256 of every verified source file and
    every converted file — what this container actually runs.

Exit 0 when every route answered and at least MIN_SURVIVAL of the answers kept
their placeholders; 1 otherwise; 2 when the service never became ready. It
writes nothing anywhere; no message text of ours is involved, the sentences are
below.
"""

from __future__ import annotations

import json
import re
import statistics
import sys
import time
import urllib.error
import urllib.request

from server import MODELS_JSON  # one path to the manifest, the server's

URL = "http://127.0.0.1:8793"
MIN_SURVIVAL = 0.8
READY_S = 240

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


def post(model: str, text: str) -> tuple[int, dict, float]:
    body = json.dumps({"model": model, "text": text}).encode()
    req = urllib.request.Request(f"{URL}/translate", data=body, headers={"Content-Type": "application/json"})
    t0 = time.monotonic()
    try:
        with urllib.request.urlopen(req, timeout=30) as r:  # noqa: S310 — loopback
            return r.status, json.loads(r.read()), time.monotonic() - t0
    except urllib.error.HTTPError as e:
        return e.code, {}, time.monotonic() - t0


def translate(model: str, text: str) -> tuple[str | None, float]:
    """Retry while the model loads (503 loading) or the sentence is still being translated (202 pending)."""
    deadline = time.monotonic() + READY_S
    while True:
        status, body, dt = post(model, text)
        if status == 200:
            return body.get("text"), dt
        if status not in (202, 503) or time.monotonic() > deadline:
            return None, dt
        time.sleep(2)


def intact(out: str, n: int) -> bool:
    found = PH.findall(out)
    return sorted(found) == [str(i) for i in range(1, n + 1)]


def main() -> int:
    try:
        with urllib.request.urlopen(f"{URL}/healthz", timeout=5) as r:  # noqa: S310
            print("health:", r.read().decode())
    except OSError as e:
        print(f"✗ the translator does not answer on {URL}: {e}", file=sys.stderr)
        return 2
    ok = True
    with open(MODELS_JSON, encoding="utf-8") as fh:
        plan = routes(json.load(fh))
    for lang, steps in plan.items():
        kept = answered = 0
        lat: list[float] = []
        sample = ""
        for s in SENTENCES:
            n = len(PH.findall(s))
            text: str | None = s
            src = s
            for step in steps:  # the first pass warms (loads) each model
                src = text
                text, _ = translate(step, text)
                if text is None:
                    break
            if text is None or src is None:
                continue
            # a second, timed call of the route's last step on the same input: the warm latency
            _, dt = translate(steps[-1], src)
            lat.append(dt)
            answered += 1
            kept += 1 if intact(text, n) else 0
            sample = sample or f"{s}\n      → {text}"
        rate = kept / answered if answered else 0.0
        med = statistics.median(lat) * 1000 if lat else float("nan")
        worst = max(lat) * 1000 if lat else float("nan")
        print(f"{lang}: {answered}/{len(SENTENCES)} answered, placeholders kept {kept}/{answered} ({rate:.0%}), warm latency median {med:.0f} ms, worst {worst:.0f} ms")
        if sample:
            print(f"   e.g. {sample}")
        if answered < len(SENTENCES) or rate < MIN_SURVIVAL:
            ok = False
    print("\nMANIFEST.sha256 (what this image runs):")
    with open("/models/MANIFEST.sha256", encoding="utf-8") as fh:
        print(fh.read().rstrip())
    print("\n✓ translator smoke passed" if ok else f"\n✗ translator smoke FAILED: a route did not answer every sentence or kept placeholders below {MIN_SURVIVAL:.0%}")
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
