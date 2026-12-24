"""Do two builds of CTranslate2 translate alike, and how fast?

    python compare.py run [mkl|onednn|ruy=<sha256 of that wheel>]...
    python compare.py report                           > report.md
    python compare.py total <limit>                    > total.md
    python compare.py judge onednn|mkl <limit>

It takes no path. In the repository `run` reads converted/ (the models) and
writes results/run.json, which `report` reads; the builds are the ones
compare.sh installs, each in /opt/builds/<name>. `total` reads the results in compared/
and writes total/total.json. `judge` reads found/, where the workflow that
publishes puts total.json and the wheels.

`run` asks several builds, each in a process of its own python, for the same
translations: sentence by sentence in turn, the order changing each time, so
that a runner that gets slower or faster does so for all. Each process uses the
model server's own loader (models/server.py: int8, one thread, beam 2). Models
from German get the sentences; models from English get their translations into
English by the FIRST build, the published wheel.

`total` puts the parts together. Where a model was compared on several runners,
those with Intel's processor count alone. It fails when a model is missing, or
when a build that should do just what the wheel does (LIKE) gives more than
<limit> other lines. It also fails when the parts did not all compare the same
wheels: a workflow run again builds new ones, and an Intel result of the wheels
before must not speak for them. `judge` decides whether a variant may be
published: no model missing, each compared on an Intel processor, within the
limit, and the files to publish are the wheels that were compared.

A runner may have another processor than an Intel processor, as the published
wheel expects. AVX2 is forced on all three places that choose for themselves,
so that eight-bit products saturate as they do on a processor without AVX-512
and VNNI; the times show a direction and no more.
"""

from __future__ import annotations

import glob
import hashlib
import json
import os
import platform
import re
import statistics
import subprocess
import sys
import time

ROOT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..")
CONVERTED, RUN = os.path.join(ROOT, "converted"), os.path.join(ROOT, "results", "run.json")
SENTENCES = os.path.join(ROOT, "test", "parity", "answers", "sentences.json")
COMPARED, TOTAL, FOUND = os.path.join(ROOT, "compared"), os.path.join(ROOT, "total", "total.json"), os.path.join(ROOT, "found")
PYTHON = {name: f"/opt/builds/{name}/bin/python" for name in ("published", "mkl", "onednn", "ruy")}
INTO_ENGLISH = "opus-mt-de-en"
FIRST = "published"
FORCED = {"CT2_FORCE_CPU_ISA": "AVX2", "ONEDNN_MAX_CPU_ISA": "AVX2", "MKL_ENABLE_INSTRUCTIONS": "AVX2"}
# As the wheel does by itself on an Intel processor.
WITH_MKL = {FIRST: {"CT2_USE_MKL": "1"}, "mkl": {"CT2_USE_MKL": "1"}}
LIKE = {"amd64": "mkl", "arm64": "ruy"}
ROUNDS = 2


def processor() -> str:
    try:
        with open("/proc/cpuinfo", encoding="utf-8") as fh:
            names = [line.partition(":")[2].strip() for line in fh if line.startswith("model name")]
        return names[0] if names else platform.machine()
    except OSError:
        return platform.machine()


def every_model() -> dict:
    with open(os.path.join(ROOT, "models", "models.json"), encoding="utf-8") as fh:
        return json.load(fh)["models"]


# --- the process of one build --------------------------------------------
def worker() -> int:
    """Loads and translates what each line asks. Only answers go to the output: the library's log goes to the errors."""
    answers = os.fdopen(os.dup(1), "w", encoding="utf-8")
    os.dup2(2, 1)
    sys.path.insert(0, os.path.join(ROOT, "models"))
    import ctranslate2  # noqa: PLC0415 — the build to look at
    import server  # noqa: PLC0415

    load = server.ct2_loader(CONVERTED, server.target_tokens({"models": every_model()}))
    run = None

    def say(**what) -> None:
        answers.write(json.dumps(what) + "\n")
        answers.flush()

    say(version=ctranslate2.__version__)
    for line in sys.stdin:
        q = json.loads(line)
        if "model" in q:
            run = None  # the last one goes before the next comes
            run = load(q["model"])
            say(ready=q["model"])
        else:
            t0 = time.perf_counter()
            text = run(q["text"])
            say(text=text, ms=(time.perf_counter() - t0) * 1000)
    return 0


class Build:
    def __init__(self, name: str, wheel: str = "") -> None:
        env = {**os.environ, "CT2_VERBOSE": "1"}
        if platform.machine() == "x86_64":
            env |= FORCED | WITH_MKL.get(name, {})
        self.name, self.wheel = name, wheel
        self.proc = subprocess.Popen([PYTHON[name], os.path.abspath(__file__), "worker"], env=env, text=True, encoding="utf-8",
                                     stdin=subprocess.PIPE, stdout=subprocess.PIPE)
        self.version = self._answer()["version"]

    def _answer(self) -> dict:
        line = self.proc.stdout.readline()
        if not line:
            raise RuntimeError(f"{self.name} ended with {self.proc.wait()}")
        return json.loads(line)

    def ask(self, **what) -> dict:
        self.proc.stdin.write(json.dumps(what) + "\n")
        self.proc.stdin.flush()
        return self._answer()

    def end(self) -> None:
        self.proc.stdin.close()
        self.proc.wait()


# --- the comparison ------------------------------------------------------
def ask_all(builds: list, model: str, asked: list[str]) -> tuple[dict, dict]:
    """Every sentence to every build in turn, ROUNDS times: the answers and the times."""
    texts, times = {b.name: [] for b in builds}, {b.name: [] for b in builds}
    for n in range(ROUNDS * len(asked)):
        r, i = divmod(n, len(asked))
        turn = (i + r) % len(builds)
        for b in builds[turn:] + builds[:turn]:
            a = b.ask(text=asked[i])
            times[b.name].append(a["ms"])
            if r == 0:
                texts[b.name].append(a["text"])
            elif texts[b.name][i] != a["text"]:
                raise ValueError(f"{b.name}: {model} translates {asked[i]!r} differently the second time")
    return texts, times


def compare(builds: list, sentences: list[str], models: dict) -> dict:
    """What each build answers, and the time of each answer. The first of the builds sets the English sentences."""
    out: dict = {}
    for model in sorted(models, key=lambda n: (n != INTO_ENGLISH, n)):
        asked = sentences if models[model]["src"] == "de" else out[INTO_ENGLISH]["out"][builds[0].name]
        for b in builds:
            b.ask(model=model)
            b.ask(text=asked[0])  # the first call also fills caches
        texts, times = ask_all(builds, model, asked)
        out[model] = {"asked": asked, "out": texts, "ms": times}
        print(f"{model}: " + ", ".join(f"{n} {statistics.median(t):.0f} ms" for n, t in times.items()), file=sys.stderr, flush=True)
    return out


def differing(m: dict, name: str) -> list[tuple[str, str, str]]:
    if not len(m["asked"]) == len(m["out"][FIRST]) == len(m["out"][name]):
        raise ValueError(f"{name} did not answer every sentence")
    return [(q, x, y) for q, x, y in zip(m["asked"], m["out"][FIRST], m["out"][name]) if x != y]


def ratio(m: dict, name: str) -> float:
    return statistics.median(m["ms"][name]) / statistics.median(m["ms"][FIRST])


def report(run: dict) -> str:
    """A table per build, and every line that differs."""
    lines = [f"Processor: {run['processor']}; compared with **{FIRST}** ({run['builds'][FIRST]})", ""]
    if run["arch"] == "amd64" and not run["intel"]:
        lines += ["The processor is not Intel's: Intel MKL may take other paths than on an Intel processor, as the published wheel expects. Repeat this job until it gets one.", ""]
    for name, version in run["builds"].items():
        if name == FIRST:
            continue
        lines += [f"### {name} ({version})", "", f"| Model | Sentences | Identical | Median ms, {FIRST} | Median ms, {name} | Ratio |", "|-|-|-|-|-|-|"]
        other = []
        for model, m in run["models"].items():
            d = differing(m, name)
            n = len(m["asked"])
            lines.append(f"| {model} | {n} | {(n - len(d)) / n:.1%} | {statistics.median(m['ms'][FIRST]):.0f} | {statistics.median(m['ms'][name]):.0f} | {ratio(m, name):.2f} |")
            other += [f"- {model}: `{q}`\n  - {FIRST}: `{x}`\n  - {name}: `{y}`" for q, x, y in d]
        lines += ["", f"{len(other)} lines differ.", "", *other, ""]
    return "\n".join(lines)


def total(runs: list[dict]) -> dict:
    """Per platform and model: compared on Intel?, sentences, and per build the differing lines and the ratio of the times."""
    seen: dict = {}
    for r in runs:
        for model, m in r["models"].items():
            seen.setdefault((r["arch"], model), []).append((r["intel"], m))
    out: dict = {arch: {} for arch in LIKE}
    # Of every run, also of those that do not count below.
    out["wheels"] = {arch: {n: sorted({r["wheels"].get(n, "") for r in runs if r["arch"] == arch})
                            for n in sorted({n for r in runs if r["arch"] == arch for n in r["builds"]} - {FIRST})} for arch in LIKE}
    for (arch, model), found in sorted(seen.items()):
        intel = any(i for i, _ in found)
        counted = [m for i, m in found if i == intel]
        names = [n for n in counted[0]["out"] if n != FIRST]
        out[arch][model] = {
            "intel": intel, "sentences": len(counted[0]["asked"]),
            "differing": {n: max(len(differing(m, n)) for m in counted) for n in names},
            "ratio": {n: statistics.median(ratio(m, n) for m in counted) for n in names},
        }
    return out


def missing(t: dict, models) -> list[str]:
    return [f"{arch}: {m} was not compared" for arch in LIKE for m in sorted(models) if m not in t.get(arch, {})]


def too_many(t: dict, arch: str, name: str, limit: int) -> list[str]:
    absent = [f"{arch}: {m} was not compared with {name}" for m, x in t[arch].items() if name not in x["differing"]]
    n = sum(x["differing"].get(name, 0) for x in t[arch].values())
    return absent + ([f"{arch}: {name} gives {n} other lines, allowed are {limit}"] if n > limit else [])


def mixed(t: dict) -> list[str]:
    """Each build must be one and the same wheel in every run."""
    return [f"{arch}: the runs compared {len(sums)} wheels of {name} or do not name them ({', '.join(s[:12] or 'none' for s in sums)}): start a new run of the workflow"
            for arch in LIKE for name, sums in t["wheels"][arch].items() if len(sums) != 1 or not re.fullmatch(r"[0-9a-f]{64}", sums[0])]


def other_wheels(t: dict, variant: str, where: str) -> list[str]:
    """The files to publish are the wheels that were compared."""
    out = []
    for arch, name in (("amd64", variant), ("arm64", LIKE["arm64"])):
        sums = []
        for path in glob.glob(os.path.join(glob.escape(where), f"*+cpu.{name}.*.whl")):
            with open(path, "rb") as fh:
                sums.append(hashlib.sha256(fh.read()).hexdigest())
        if len(sums) != 1:
            out.append(f"{arch}: expected one wheel of {name} to publish, found {len(sums)}")
        elif sums != t["wheels"][arch].get(name):
            out.append(f"{arch}: the wheel of {name} to publish ({sums[0][:12]}) is not the one that was compared")
    return out


def judge(t: dict, variant: str, limit: int, models) -> list[str]:
    """Why the variant must not be published; empty when it may."""
    out = missing(t, models) + mixed(t)
    out += [f"amd64: {m} was not compared on an Intel processor" for m, x in t["amd64"].items() if not x["intel"]]
    return out + too_many(t, "amd64", variant, limit) + too_many(t, "arm64", LIKE["arm64"], limit)


def total_report(t: dict, wrong: list[str]) -> str:
    lines = ["## All parts together", ""]
    for arch in LIKE:
        found = t[arch]
        names = sorted({n for x in found.values() for n in x["differing"]})
        lines += [f"### {arch}", "", "| Model | Intel run | Sentences | " + " | ".join(f"{n}: other lines | {n}: time / {FIRST}" for n in names) + " |", "|-|-|-|" + "-|-|" * len(names)]
        for model, x in found.items():
            lines.append(f"| {model} | {'yes' if x['intel'] else 'no'} | {x['sentences']} | " + " | ".join(f"{x['differing'][n]} | {x['ratio'][n]:.2f}" for n in names) + " |")
        for n in names:
            lines.append(f"\n{n}: {sum(x['differing'][n] for x in found.values())} of {sum(x['sentences'] for x in found.values())} lines differ, "
                         f"median time {statistics.median(x['ratio'][n] for x in found.values()):.2f} of {FIRST}.")
        lines += ["", *(f"{n}: wheel {', '.join(s or 'not named' for s in sums)}" for n, sums in t["wheels"][arch].items()), ""]
    return "\n".join(lines + [f"- ✗ {w}" for w in wrong])


def limit_of(text: str) -> int:
    if not re.fullmatch(r"\d{1,4}", text, re.ASCII):
        raise SystemExit(f"compare: {text!r} is no limit")
    return int(text)


def read(path: str) -> dict:
    with open(path, encoding="utf-8") as fh:
        return json.load(fh)


def main_run(args: list[str]) -> int:
    ours = [a.partition("=")[::2] for a in args]
    if any(name not in PYTHON or name == FIRST for name, _ in ours):
        raise SystemExit(f"compare: the builds are {', '.join(n for n in PYTHON if n != FIRST)}")
    builds = [Build(FIRST), *(Build(name, wheel) for name, wheel in ours)]
    done = compare(builds, read(SENTENCES), every_model())
    for b in builds:
        b.end()
    cpu = processor()
    with open(RUN, "w", encoding="utf-8") as fh:
        json.dump({"arch": {"x86_64": "amd64", "aarch64": "arm64"}[platform.machine()], "processor": cpu, "intel": "Intel" in cpu,
                   "builds": {b.name: b.version for b in builds},
                   "wheels": {b.name: b.wheel for b in builds if b.name != FIRST}, "models": done}, fh, ensure_ascii=False)
    return 0


def main_report() -> int:
    print(report(read(RUN)))
    return 0


def main_total(limit: int) -> int:
    t = total([read(p) for p in sorted(glob.glob(os.path.join(COMPARED, "*.json")))])
    wrong = missing(t, every_model()) + mixed(t)
    for arch, name in LIKE.items():
        wrong += too_many(t, arch, name, limit)
    with open(TOTAL, "w", encoding="utf-8") as fh:
        json.dump(t, fh, indent=1)
    print(total_report(t, wrong))
    return 1 if wrong else 0


def main_judge(variant: str, limit: int) -> int:
    t = read(os.path.join(FOUND, "total.json"))
    wrong = judge(t, variant, limit, every_model()) + other_wheels(t, variant, FOUND)
    for w in wrong:
        print(f"✗ {w}", file=sys.stderr)
    return 1 if wrong else 0


def main(argv: list[str]) -> int:
    what, args = (argv[1], argv[2:]) if len(argv) > 1 else ("", [])
    if what == "run" and args:
        return main_run(args)
    if what == "total" and len(args) == 1:
        return main_total(limit_of(args[0]))
    if what == "judge" and len(args) == 2 and args[0] in ("onednn", "mkl"):
        return main_judge(args[0], limit_of(args[1]))
    if what in ("worker", "report") and not args:
        return worker() if what == "worker" else main_report()
    print(__doc__, file=sys.stderr)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv))
