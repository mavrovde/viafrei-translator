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

`total` puts the parts together, with the results of every attempt of a run.
Where a model was compared on several runners, those with Intel's processor
count alone, and of these the one with most differing lines: a good result never
hides a bad one. A run whose time was over may be repeated, and the differing
lines it had found still count. A build that crashed, or that gave one sentence
two translations, stays a fault whatever comes later. It fails when a model is missing, or
when a build that should do just what the wheel does (LIKE) gives more than
<limit> other lines. It also fails when the parts did not all compare the same
wheels: a workflow run again builds new ones, and an Intel result of the wheels
before must not speak for them. `judge` decides whether a variant may be
published: no model missing, each compared on an Intel processor, within the
limit, and the files to publish are the wheels that were compared.

Each build chooses its library by itself, as it would in use: with Intel MKL
inside it takes that on Intel's processors and oneDNN on any other. So a runner
with another processor compares oneDNN with oneDNN and says nothing about MKL;
MKL forced there takes thirty times as long. The times show a direction and no
more.

AVX2 is forced on all three places that choose for themselves, so that eight-bit
products saturate as they do on a processor without AVX-512 and VNNI. That is
what counts. Beside it each build runs as the processor lets it (`mkl-native`,
compared with `published-native`), and the wheel a second time in a process of
its own (`published-again`): how often the wheel differs from itself says what a
difference of ours is worth. These extra ones are asked once and not judged.

`run` says how far it is and shows each line that differs when it comes. After
BUDGET_S seconds it stops: what is complete is written and reported, the report
names what is missing, and it exits with 1.
"""

from __future__ import annotations

import glob
import hashlib
import json
import os
import platform
import re
import signal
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
NATIVE, AGAIN = "-native", "-again"
LIKE = {"amd64": "mkl", "arm64": "ruy"}
ROUNDS = 2
BUDGET_S = 480
STEP = 20  # sentences between two lines of progress
PLACEHOLDER = re.compile(r"\[\s*(\d+)\s*\]")


class NotFinished(Exception):
    """The time is over."""


def extra(name: str) -> bool:
    """Whether this is a build run in another way, which is not judged."""
    return name.endswith((NATIVE, AGAIN))


def reference(name: str) -> str:
    """The build that `name` is compared with."""
    return FIRST + NATIVE if name.endswith(NATIVE) and name != FIRST + NATIVE else FIRST


def processor(path: str = "/proc/cpuinfo") -> tuple[str, bool]:
    """Its name, and whether it is Intel's. The vendor's id says that, as it does for CTranslate2 itself; the name is
    written "Intel(R)" on one model and "INTEL(R)" on another."""
    try:
        with open(path, encoding="utf-8") as fh:
            fields = {key.strip(): value.strip() for key, _, value in reversed([line.partition(":") for line in fh])}
    except OSError:
        fields = {}
    return fields.get("model name", platform.machine()), fields.get("vendor_id") == "GenuineIntel"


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
    def __init__(self, name: str) -> None:
        env = {**os.environ, "CT2_VERBOSE": "1"}
        if platform.machine() == "x86_64" and not name.endswith(NATIVE):
            env |= FORCED
        self.name = name
        self.proc = subprocess.Popen([PYTHON[name.partition("-")[0]], os.path.abspath(__file__), "worker"], env=env, text=True, encoding="utf-8",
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
        self.proc.kill()  # it may still be translating
        self.proc.wait()


# --- the comparison ------------------------------------------------------
def tell(text: str) -> None:
    print(f"[{time.strftime('%H:%M:%S')}] {text}", file=sys.stderr, flush=True)


def show_differing(model: str, asked: str, texts: dict, i: int) -> None:
    for name, answers in texts.items():
        ref = reference(name)
        if answers[i] != texts[ref][i]:
            tell(f"DIFFERS {model}: {asked!r}: {ref} {texts[ref][i]!r}, {name} {answers[i]!r}")


def ask_all(builds: list, model: str, asked: list[str], texts: dict) -> dict:
    """Every sentence to every build in turn, ROUNDS times (the extra ones once): the answers go into `texts`, the times back."""
    texts |= {b.name: [] for b in builds}
    times = {b.name: [] for b in builds}
    judged = [b for b in builds if not extra(b.name)]
    for n in range(ROUNDS * len(asked)):
        r, i = divmod(n, len(asked))
        now = builds if r == 0 else judged
        turn = (i + r) % len(now)
        for b in now[turn:] + now[:turn]:
            a = b.ask(text=asked[i])
            times[b.name].append(a["ms"])
            if r == 0:
                texts[b.name].append(a["text"])
            elif texts[b.name][i] != a["text"]:
                raise ValueError(f"{b.name}: {model} translates {asked[i]!r} differently the second time")
        if r == 0:
            show_differing(model, asked[i], texts, i)
        if (n + 1) % STEP == 0:
            tell(f"{model}: {n + 1} of {ROUNDS * len(asked)}")
    return times


def compare(builds: list, sentences: list[str], models: dict, out: dict | None = None, begun: dict | None = None) -> dict:
    """What each build answers, and the time of each answer; a model goes into `out` when it is complete and is in
    `begun` until then. The first of the builds sets the English sentences."""
    out = {} if out is None else out
    begun = {} if begun is None else begun
    for number, model in enumerate(sorted(models, key=lambda n: (n != INTO_ENGLISH, n)), 1):
        tell(f"{model}: model {number} of {len(models)}")
        asked = sentences if models[model]["src"] == "de" else out[INTO_ENGLISH]["out"][builds[0].name]
        for b in builds:
            b.ask(model=model)
            b.ask(text=asked[0])  # the first call also fills caches
        begun[model] = {"asked": asked, "out": {}}
        times = ask_all(builds, model, asked, begun[model]["out"])
        out[model] = {**begun.pop(model), "ms": times}
        tell(f"{model}: " + ", ".join(f"{n} {statistics.median(t):.0f} ms" for n, t in times.items()))
    return out


def differing(m: dict, name: str) -> list[tuple[str, str, str]]:
    ref = m["out"][reference(name)]
    if not len(m["asked"]) == len(ref) == len(m["out"][name]):
        raise ValueError(f"{name} did not answer every sentence")
    return [(q, x, y) for q, x, y in zip(m["asked"], ref, m["out"][name]) if x != y]


def keeps(asked: str, answer: str) -> bool:
    """Every placeholder is in the answer, each as often as in the sentence."""
    return sorted(PLACEHOLDER.findall(asked)) == sorted(PLACEHOLDER.findall(answer))


def lost(m: dict, name: str) -> int:
    """How many answers lost or doubled a placeholder: worse than another wording."""
    return sum(not keeps(q, a) for q, a in zip(m["asked"], m["out"][name]))


def ratio(m: dict, name: str) -> float:
    return statistics.median(m["ms"][name]) / statistics.median(m["ms"][reference(name)])


def speed(times: list[float]) -> str:
    return f"{statistics.median(times):.0f} ({statistics.mean(times):.0f})"


def table(head: list[str], rows: list[list]) -> list[str]:
    def row(cells) -> str:
        return "| " + " | ".join(str(c).replace("|", "\\|") for c in cells) + " |"
    return [row(head), "|" + "-|" * len(head), *(row(r) for r in rows), ""]


def so_far(begun: dict) -> dict:
    """Of the model that was not completed: the sentences that every build has answered."""
    out = {}
    for model, m in begun.items():
        n = min(map(len, m["out"].values()), default=0)
        if n:
            out[model] = {"asked": m["asked"][:n], "out": {b: t[:n] for b, t in m["out"].items()}}
    return out


def side_by_side(run: dict) -> list[str]:
    """Every sentence that a judged build translates otherwise than the wheel, all answers beside each other."""
    names = [n for n in run["builds"] if not extra(n)]
    out = []
    for model, m in {**run["models"], **run.get("begun", {})}.items():
        rows = [[q, *(a if keeps(q, a) else f"{a} **(placeholder lost)**" for a in answers)]
                for q, *answers in zip(m["asked"], *(m["out"][n] for n in names)) if len(set(answers)) > 1]
        if rows:
            out += [f"#### {model}: {len(rows)} sentences", "", *table(["Sentence", *names], rows)]
    return out or ["None.", ""]


def report(run: dict) -> str:
    """The speeds, how many lines differ, and every line that does."""
    names = list(run["builds"])
    lines = [f"Processor: {run['processor']}; compared with **{FIRST}** ({run['builds'].get(FIRST, 'did not start')}): "
             + ", ".join(f"{n} {v}" for n, v in run["builds"].items() if not extra(n) and n != FIRST), ""]
    if run.get("fault"):
        lines += [f"**✗ NOT FINISHED: {run['fault']}. Without a result: {', '.join(run['unfinished']) or 'none'}.**", ""]
    if run["arch"] == "amd64" and not run["intel"]:
        lines += ["The processor is not Intel's: all builds use oneDNN here, and nothing is said about Intel MKL. Repeat this job until it gets an Intel processor, as the published wheel expects.", ""]
    n = sum(len(m["asked"]) for m in run["models"].values())
    lines += [f"{n} sentences compared in {len(run['models'])} models.", "", "### Milliseconds for one sentence: median (mean)", ""]
    lines += table(["Model", *names], [[model, *(speed(m["ms"][b]) for b in names)] for model, m in run["models"].items()])
    others = [n for n in names if n != FIRST]
    lines += ["### Lines that differ", ""]
    lines += table(["Model", "Sentences", *(f"{n} against {reference(n)}" for n in others)],
                   [[model, len(m["asked"]), *(len(differing(m, n)) for n in others)] for model, m in run["models"].items()])
    lines += ["### Lines that lost a placeholder", ""]
    lines += table(["Model", *names], [[model, *(lost(m, n) for n in names)] for model, m in run["models"].items()])
    return "\n".join([*lines, "### The lines, side by side", "", *side_by_side(run)])


def total(runs: list[dict]) -> dict:
    """Per platform and model: compared on Intel?, sentences, and per build the differing lines and the ratio of the times."""
    seen: dict = {}
    cut_off: dict = {}
    speeds: dict = {arch: {} for arch in LIKE}
    for r in runs:
        for model, m in r.get("begun", {}).items():
            cut_off.setdefault((r["arch"], model, r["intel"]), []).append(m)
        for model, m in r["models"].items():
            seen.setdefault((r["arch"], model), []).append((r["intel"], m))
            speeds[r["arch"]].setdefault(model, {})[r["processor"]] = {b: speed(t) for b, t in m["ms"].items()}
    out: dict = {arch: {} for arch in LIKE}
    # Of every run, also of those that do not count below.
    out["wheels"] = {arch: {n: sorted({r["wheels"].get(n, "") for r in runs if r["arch"] == arch})
                            for n in sorted({n for r in runs if r["arch"] == arch for n in r["builds"] if n in PYTHON} - {FIRST})} for arch in LIKE}
    out["speeds"] = speeds
    out["lasting"] = sorted({f"{r['arch']}: {r['fault']}" for r in runs if r.get("lasting")})
    for (arch, model), found in sorted(seen.items()):
        intel = any(i for i, _ in found)
        counted = [m for i, m in found if i == intel]
        names = [n for n in counted[0]["out"] if n != FIRST]
        out[arch][model] = {
            "intel": intel, "sentences": len(counted[0]["asked"]),
            "differing": {n: max(len(differing(m, n)) for m in counted + cut_off.get((arch, model, intel), [])) for n in names},
            "lost": {n: max(lost(m, n) for m in counted) for n in counted[0]["out"]},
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
    out = missing(t, models) + mixed(t) + t["lasting"]
    out += [f"amd64: {m} was not compared on an Intel processor" for m, x in t["amd64"].items() if not x["intel"]]
    return out + too_many(t, "amd64", variant, limit) + too_many(t, "arm64", LIKE["arm64"], limit)


def count_tables(found: dict) -> list[str]:
    """Per model and in all: the lines that differ, and those that lost a placeholder."""
    names = sorted({n for x in found.values() for n in x["differing"]}, key=lambda n: (extra(n), n))
    everyone = [FIRST, *names]
    if not found:
        return ["Nothing was compared.", ""]
    rows = [[model, "yes" if x["intel"] else "no", x["sentences"], *(x["differing"].get(n, "") for n in names)] for model, x in found.items()]
    rows.append(["**all**", "", sum(x["sentences"] for x in found.values()), *(sum(x["differing"].get(n, 0) for x in found.values()) for n in names)])
    gone = [[model, *(x["lost"].get(n, "") for n in everyone)] for model, x in found.items()]
    gone.append(["**all**", *(sum(x["lost"].get(n, 0) for x in found.values()) for n in everyone)])
    return ["Lines that differ from the reference:", "", *table(["Model", "Intel run", "Sentences", *(f"{n} against {reference(n)}" for n in names)], rows),
            "Lines that lost a placeholder:", "", *table(["Model", *everyone], gone)]


def speed_table(speeds: dict) -> list[str]:
    names = sorted({n for by in speeds.values() for ms in by.values() for n in ms}, key=lambda n: (extra(n), n != FIRST, n))
    rows = [[model, cpu, *(ms.get(n, "") for n in names)] for model, by in speeds.items() for cpu, ms in sorted(by.items())]
    return ["Milliseconds for one sentence, median (mean). Compare within a row only: each processor has its own speed.", "",
            *table(["Model", "Processor", *names], rows)] if rows else []


def without_mkl(t: dict, models) -> list[str]:
    """The models that no Intel run compared on amd64: MKL is used on Intel's processors alone."""
    return [m for m in sorted({*models, *t["amd64"]}) if not t["amd64"].get(m, {}).get("intel")]


def total_report(t: dict, wrong: list[str], models=()) -> str:
    lines = ["## All parts together", ""]
    if bare := without_mkl(t, models):
        lines += [f"**⚠ MKL not compared for: {', '.join(bare)}.** No Intel processor ran these parts; publishing is refused until one did.", ""]
    for arch in LIKE:
        lines += [f"### {arch}", "", *count_tables(t[arch]), *speed_table(t["speeds"][arch])]
        lines += [*(f"{n}: wheel {', '.join(s or 'not named' for s in sums)}" for n, sums in t["wheels"][arch].items()), ""]
    return "\n".join(lines + [f"- ✗ {w}" for w in wrong])


def limit_of(text: str) -> int:
    if not re.fullmatch(r"\d{1,4}", text, re.ASCII):
        raise SystemExit(f"compare: {text!r} is no limit")
    return int(text)


def read(path: str) -> dict:
    with open(path, encoding="utf-8") as fh:
        return json.load(fh)


def within(seconds: int, work) -> tuple[str, bool]:
    """Does the work; what ended it early, and whether that is a lasting fault, which the end of the time is not. The
    alarm also ends the wait for a build that hangs."""
    def over(*_) -> None:
        raise NotFinished(f"the {seconds} seconds were over")
    signal.signal(signal.SIGALRM, over)
    signal.alarm(seconds)
    try:
        work()
    except NotFinished as e:
        return str(e), False
    except (ValueError, RuntimeError, OSError) as e:
        return str(e) or repr(e), True
    finally:
        signal.alarm(0)
    return "", False


def main_run(args: list[str]) -> int:
    ours = [a.partition("=")[::2] for a in args]
    if any(name not in PYTHON or name == FIRST for name, _ in ours):
        raise SystemExit(f"compare: the builds are {', '.join(n for n in PYTHON if n != FIRST)}")
    names = [FIRST, *(name for name, _ in ours), FIRST + AGAIN]
    if platform.machine() == "x86_64":  # arm64 has one instruction set here
        names += [name + NATIVE for name in names[:-1]]
    builds, done, begun = [], {}, {}

    def work() -> None:
        for name in names:
            builds.append(Build(name))
        compare(builds, read(SENTENCES), every_model(), done, begun)
    fault, lasting = within(BUDGET_S, work)
    for b in builds:
        b.end()
    if fault:
        tell(f"NOT FINISHED: {fault}")
    cpu, intel = processor()
    with open(RUN, "w", encoding="utf-8") as fh:
        json.dump({"arch": {"x86_64": "amd64", "aarch64": "arm64"}[platform.machine()], "processor": cpu, "intel": intel,
                   "builds": {b.name: b.version for b in builds},
                   "wheels": dict(ours), "begun": so_far(begun),
                   "fault": fault, "lasting": lasting, "unfinished": sorted(set(every_model()) - set(done)), "models": done}, fh, ensure_ascii=False)
    return 1 if fault else 0


def main_report() -> int:
    print(report(read(RUN)))
    return 0


def main_total(limit: int) -> int:
    t = total([read(p) for p in sorted(glob.glob(os.path.join(COMPARED, "*.json")))])
    wrong = missing(t, every_model()) + mixed(t) + t["lasting"]
    for arch, name in LIKE.items():
        wrong += too_many(t, arch, name, limit)
    with open(TOTAL, "w", encoding="utf-8") as fh:
        json.dump(t, fh, indent=1)
    print(total_report(t, wrong, every_model()))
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
