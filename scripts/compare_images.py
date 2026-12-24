"""Do two images of the model server translate alike, how fast, and in how much memory?

scripts/compare-images.sh starts the two containers and runs this; it takes no
arguments. Every sentence of test/parity/answers/sentences.json goes through every
model, one image after the other and the order changing each time, so that a
machine that gets slower does so for both. A model from English gets the OLD
image's translations into English. The time is taken inside each container, from
the request to the answer, with the model loaded.

The report, on the output, names per model how many translations are the same and
the seconds per text, then the memory, then every translation that differs.
Exit 1 when a text was not answered, when the images hold different revisions of a
model, or when the new image's server was stopped for its memory or had
LIMIT_MIB or more. A translation that differs is listed and is no error: a person
reads those.
"""

from __future__ import annotations

import json
import os
import statistics
import subprocess
import sys

ROOT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..")
OLD, NEW = "old", "new"
CONTAINER = {OLD: "viafrei-compare-old", NEW: "viafrei-compare-new"}
INTO_ENGLISH = "opus-mt-de-en"
LIMIT_MIB = 1024

# Runs inside a container, for the whole comparison: a request a line, an answer a line.
INSIDE = '''
import json, sys, time, urllib.error, urllib.request
def post(q):
    r = urllib.request.Request("http://127.0.0.1:8793/translate", data=json.dumps(q).encode(), headers={"Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(r, timeout=30) as a:
            return a.status, json.loads(a.read())
    except urllib.error.HTTPError as e:
        return e.code, {}
    except OSError:
        return 0, {}
for line in sys.stdin:
    q, start, end = json.loads(line), time.monotonic(), time.monotonic() + 240
    while True:
        status, a = post(q)
        now = time.monotonic()
        if status not in (0, 202, 503) or now > end:
            break
        time.sleep(0.02 if status == 202 else 0.5)
        if status != 202:
            start = time.monotonic()
    print(json.dumps({"status": status, "text": a.get("text"), "model": a.get("model"), "s": now - start}), flush=True)
'''


class Image:
    """One running container."""

    def __init__(self, name: str) -> None:
        self.name = name
        self.proc = subprocess.Popen(["docker", "exec", "-i", CONTAINER[name], "python", "-u", "-c", INSIDE],
                                     text=True, encoding="utf-8", stdin=subprocess.PIPE, stdout=subprocess.PIPE)

    def ask(self, model: str, text: str) -> dict:
        self.proc.stdin.write(json.dumps({"model": model, "text": text}) + "\n")
        self.proc.stdin.flush()
        line = self.proc.stdout.readline()
        if not line:
            raise SystemExit(f"compare-images: the {self.name} container ended")
        return json.loads(line)

    def memory(self) -> dict:
        """The server's highest resident memory in MiB, and how often the kernel stopped something for the limit."""
        def read(path: str) -> dict[str, str]:
            text = subprocess.run(["docker", "exec", CONTAINER[self.name], "cat", path], check=True, capture_output=True, text=True).stdout
            return {k.rstrip(":"): v for k, v, *_ in (line.split() for line in text.splitlines() if len(line.split()) > 1)}
        return {"mib": int(read("/proc/1/status")["VmHWM"]) / 1024, "killed": int(read("/sys/fs/cgroup/memory.events")["oom_kill"])}


def ask_all(images: list, model: str, asked: list[str], first: str) -> dict:
    """Every text to every image, the order changing each time; `first` goes before and is not counted."""
    for i in images:
        i.ask(model, first)  # loads the model, and fills caches
    got: dict = {i.name: [] for i in images}
    for n, text in enumerate(asked):
        for i in images if n % 2 == 0 else images[::-1]:
            got[i.name].append(i.ask(model, text))
    return got


def compare(images: list, sentences: list[str], models: dict) -> dict:
    """What each image answers per model; the first of the images sets the English sentences."""
    out: dict = {}
    for model in sorted(models, key=lambda n: (n != INTO_ENGLISH, n)):
        if models[model]["src"] == "de":
            asked, first = sentences, "Hallo."
        else:
            asked, first = [a["text"] or "" for a in out[INTO_ENGLISH]["got"][images[0].name]], "Hello."
        out[model] = {"asked": asked, "got": ask_all(images, model, asked, first)}
        print(f"{model}: {len(asked)} texts", file=sys.stderr, flush=True)
    return out


def seconds(m: dict, name: str) -> float:
    return statistics.median(a["s"] for a in m["got"][name])


def differing(m: dict) -> list[tuple[str, str, str]]:
    return [(q, a["text"], b["text"]) for q, a, b in zip(m["asked"], m["got"][OLD], m["got"][NEW]) if a["text"] != b["text"]]


def wrong(found: dict, memory: dict) -> list[str]:
    out = []
    for model, m in found.items():
        for name in (OLD, NEW):
            n = sum(a["status"] != 200 or not a["text"] for a in m["got"][name])
            if n:
                out.append(f"{model}: the {name} image left {n} of {len(m['asked'])} texts without an answer")
        served = {name: {a["model"] for a in m["got"][name] if a["model"]} for name in (OLD, NEW)}
        if served[OLD] != served[NEW]:
            out.append(f"{model}: the images hold {sorted(served[OLD])} and {sorted(served[NEW])}")
    if memory[NEW]["killed"]:
        out.append(f"the new image went over the limit of {LIMIT_MIB} MiB {memory[NEW]['killed']} times")
    if memory[NEW]["mib"] >= LIMIT_MIB:
        out.append(f"the new image's server took {memory[NEW]['mib']:.0f} MiB, allowed are less than {LIMIT_MIB}")
    return out


def report(found: dict, memory: dict, faults: list[str], about: str) -> str:
    other = [(model, *d) for model, m in found.items() for d in differing(m)]
    texts = sum(len(m["asked"]) for m in found.values())
    lines = ["# The old and the new models image", "", about, "",
             f"{texts - len(other)} of {texts} translations are the same, {len(other)} differ.", "",
             "| Model | Texts | Same | Seconds per text, old | Seconds per text, new | New / old |", "|-|-|-|-|-|-|"]
    for model, m in found.items():
        old, new, n = seconds(m, OLD), seconds(m, NEW), len(m["asked"])
        lines.append(f"| {model} | {n} | {n - len(differing(m))} | {old:.3f} | {new:.3f} | {new / old:.2f} |")
    lines += ["", "The seconds are medians.", ""]
    lines += [f"Memory, {name}: the server took at most {memory[name]['mib']:.0f} MiB, stopped for its memory {memory[name]['killed']} times." for name in (OLD, NEW)]
    lines += ["", *(f"- ✗ {w}" for w in faults), "", "## Every translation that differs", ""]
    lines += [f"- {model}: `{q}`\n  - old: `{a}`\n  - new: `{b}`" for model, q, a, b in other] or ["None."]
    return "\n".join(lines)


def main() -> int:
    if len(sys.argv) > 1:
        print("compare_images: takes no arguments; scripts/compare-images.sh runs it", file=sys.stderr)
        return 2
    with open(os.path.join(ROOT, "test", "parity", "answers", "sentences.json"), encoding="utf-8") as fh:
        sentences = json.load(fh)
    with open(os.path.join(ROOT, "models", "models.json"), encoding="utf-8") as fh:
        models = json.load(fh)["models"]
    images = [Image(OLD), Image(NEW)]
    found = compare(images, sentences, models)
    memory = {i.name: i.memory() for i in images}
    faults = wrong(found, memory)
    print(report(found, memory, faults, os.environ.get("ABOUT", "")))
    return 1 if faults else 0


if __name__ == "__main__":
    sys.exit(main())
