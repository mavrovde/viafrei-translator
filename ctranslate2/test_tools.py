"""Unit tests of check_wheel.py and compare.py: stdlib only, no wheel, no model.
scripts/models.test.sh runs them."""

from __future__ import annotations

import contextlib
import copy
import hashlib
import io
import os
import shutil
import sys
import tempfile
import time
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import check_wheel  # noqa: E402
import compare  # noqa: E402

INFO = "ctranslate2-4.5.0.dist-info/licenses/"
ARCHIVES = {
    "onednn": "third_party/cpu_features/libcpu_features.a /usr/local/lib64/libdnnl.a",
    "mkl": "third_party/cpu_features/libcpu_features.a -Wl,--start-group /opt/mkl/lib/libmkl_core.a /opt/mkl/lib/libmkl_intel_ilp64.a "
           "/opt/mkl/lib/libmkl_gnu_thread.a -Wl,--end-group /usr/local/lib64/libdnnl.a",
    "ruy": "/opt/OpenBLAS/lib/libopenblas.a third_party/ruy/ruy/libruy_ctx.a third_party/ruy/ruy/libruy_kernel_arm.a libcpuinfo.a libclog.a",
}


def link(variant: str) -> str:
    return ("/opt/rh/gcc-toolset-14/root/usr/bin/c++ -fPIC -O3 -shared -Wl,-soname,libctranslate2.so.4 -o libctranslate2.so.4.5.0 "
            f"CMakeFiles/ctranslate2.dir/src/a.cc.o -lpthread {ARCHIVES[variant]} /opt/x/libgomp.so /usr/lib64/libpthread.so -ldl\n")


def wheel(variant: str) -> dict[str, bytes]:
    """The files of a wheel that is as it should be."""
    marks = b"".join(m for n, m in check_wheel.MARKS.items() if n in check_wheel.HOLDS[variant] and n != "libgomp")
    files = {
        "ctranslate2.libs/libctranslate2-0a.so.4.5.0": b"\x7fELF" + marks,
        "ctranslate2.libs/libgomp-0b.so.1.0.0": b"\x7fELF" + check_wheel.MARKS["libgomp"],
        "ctranslate2/__init__.py": b"libcublas.so",
    }
    return files | {f"{INFO}{n}/{t}": b"x" * 300 for n in check_wheel.HOLDS[variant] for t in check_wheel.TEXTS.get(n, {"LICENSE"})}


def quiet(_: bytes) -> list[str]:
    return ["libc.so.6", "libgomp-0b.so.1.0.0"]


def faults(variant: str, files: dict[str, bytes], linked: str | None = None, ask=quiet) -> list[str]:
    return check_wheel.faults(variant, files, linked or link(variant), ask)


class CheckWheel(unittest.TestCase):
    def test_a_wheel_as_it_should_be_has_no_fault(self) -> None:
        for variant in check_wheel.HOLDS:
            self.assertEqual(faults(variant, wheel(variant)), [], variant)

    def test_libgomp_is_known_by_its_file_and_by_its_flag(self) -> None:
        # CMake names the file or the flag, as it finds the library.
        for variant in check_wheel.HOLDS:
            by_flag = link(variant).replace("/opt/x/libgomp.so", "-lgomp")
            self.assertNotEqual(by_flag, link(variant))
            self.assertEqual(faults(variant, wheel(variant), by_flag), [])
            self.assertEqual(faults(variant, wheel(variant), by_flag.replace("-lgomp ", "")), ["is not linked with libgomp"])

    def test_cuda_is_refused_in_every_variant(self) -> None:
        for variant in check_wheel.HOLDS:
            for mark in check_wheel.FORBIDDEN["NVIDIA CUDA"]:
                files = wheel(variant) | {"ctranslate2.libs/libother-0c.so": b"\x7fELF" + mark}
                self.assertEqual(faults(variant, files), ["ctranslate2.libs/libother-0c.so holds NVIDIA CUDA"])

    def test_an_unknown_static_library_is_a_fault(self) -> None:
        for planted in ("/usr/lib64/libunknown.a", "-lunknown", "-Wl,--whole-archive,/x/libunknown.a", "/usr/lib64/libunknown.so",
                        "-Wl,--as-needed,-lunknown", "-Wl,-Bstatic,-lunknown,-Bdynamic", "-Wl,/x/libunknown.so", "-Wl,--push-state,/x/libunknown.so.3",
                        "-Wl,--library=unknown", "-Wl,--library,unknown", "-Wl,-l,unknown", "-Xlinker --library=unknown"):
            got = faults("onednn", wheel("onednn"), link("onednn").replace(" -ldl", f" {planted} -ldl"))
            self.assertEqual(len(got), 1, planted)
            self.assertRegex(got[0], r"^is linked with (-l|lib)unknown\S*, which is not known$")

    def test_an_option_for_the_linker_is_no_library(self) -> None:
        more = " -Wl,-rpath,/opt/x.so.d:/x -Wl,-soname,libother.so.1 -Wl,-z,relro,--gc-sections -ldl"
        self.assertEqual(faults("onednn", wheel("onednn"), link("onednn").replace(" -ldl", more)), [])

    def test_ruy_in_a_wheel_for_amd64_is_a_fault(self) -> None:
        files = wheel("onednn")
        files["ctranslate2.libs/libctranslate2-0a.so.4.5.0"] += check_wheel.MARKS["ruy"]
        self.assertEqual(faults("onednn", files), ["holds ruy, which onednn should not"])
        got = faults("onednn", wheel("onednn"), link("onednn").replace(" -ldl", " libruy_ctx.a -ldl"))
        self.assertEqual(got, ["is linked with ruy, which onednn should not hold"])

    def test_a_library_too_many_or_too_few_is_a_fault(self) -> None:
        self.assertEqual(faults("onednn", wheel("mkl"), link("mkl")),
                         ["is linked with MKL, which onednn should not hold", "holds MKL, which onednn should not", "a text that onednn does not owe: MKL/LICENSE"])
        self.assertEqual(faults("mkl", wheel("onednn"), link("onednn")), ["is not linked with MKL", "no trace of MKL", "no licence text MKL/LICENSE"])
        self.assertIn("holds no libctranslate2", faults("onednn", {}))

    def test_each_text_owed_must_be_there_by_its_name(self) -> None:
        for variant in check_wheel.HOLDS:
            for name in [n for n in wheel(variant) if n.startswith(INFO)]:
                files = wheel(variant)
                files[name] = b"short"
                self.assertEqual(faults(variant, files), [f"no licence text {name.removeprefix(INFO)}"])
        for owed in ("libgomp/COPYING3", "libgomp/COPYING.RUNTIME", "oneDNN/NOTICE-THIRD-PARTY-PROGRAMS", "half/LICENSE", "nlohmann_json/LICENSE"):
            files = wheel("mkl")
            files[INFO + owed + "-other"] = files.pop(INFO + owed)
            self.assertEqual(faults("mkl", files), [f"no licence text {owed}", f"a text that mkl does not owe: {owed}-other"])

    def test_an_unknown_system_library_is_a_fault(self) -> None:
        got = faults("onednn", wheel("onednn"), ask=lambda _: ["libmpi.so.40"])
        self.assertEqual(len(got), 2)
        self.assertIn("asks for libmpi.so.40", got[0])


MODELS = {"opus-mt-de-pl": {"src": "de"}, "opus-mt-de-en": {"src": "de"}, "opus-mt-en-ru": {"src": "en"}}


class Fake:
    """A build that answers at once; `change` marks the model it translates otherwise."""

    def __init__(self, name: str, calls: list, change: str = "none", moody: bool = False) -> None:
        self.name, self.calls, self.change, self.moody, self.model, self.n = name, calls, change, moody, "", 0

    def ask(self, model: str = "", text: str = "") -> dict:
        if model:
            self.model = model
            return {"ready": model}
        self.n += 1
        self.calls.append(self.name)
        more = "!" if self.model.endswith(self.change) else ""
        return {"text": f"{self.model[-2:]}:{text}{more}{self.n if self.moody else ''}", "ms": 2.0 if self.name == "published" else 1.0}


def sum_of(text: str) -> str:
    return hashlib.sha256(text.encode()).hexdigest()


def a_run(arch: str = "amd64", intel: bool = True, change: str = "none", models: dict | None = None, wheels: str = "1") -> dict:
    names = ["published", "mkl", "onednn"] if arch == "amd64" else ["published", "ruy"]
    builds = [Fake(n, [], change if n == names[-1] else "none") for n in names]
    return {"arch": arch, "intel": intel, "processor": "Intel X" if intel else "AMD Y", "builds": {n: "1" for n in names},
            "wheels": {n: sum_of(n + wheels) for n in names[1:]}, "models": compare.compare(builds, ["a", "b"], models or MODELS)}


class Compare(unittest.TestCase):
    def test_every_build_is_asked_the_same_and_in_turn(self) -> None:
        calls: list[str] = []
        builds = [Fake("published", calls), Fake("mkl", calls), Fake("onednn", calls, "de-en")]
        got = compare.compare(builds, ["a", "b", "c"], MODELS)
        self.assertEqual(got["opus-mt-en-ru"]["asked"], ["en:a", "en:b", "en:c"])
        self.assertEqual(got["opus-mt-de-en"]["out"]["onednn"], ["en:a!", "en:b!", "en:c!"])
        self.assertEqual(calls[3:12], ["published", "mkl", "onednn", "mkl", "onednn", "published", "onednn", "published", "mkl"])
        self.assertEqual(calls[12:15], ["mkl", "onednn", "published"])
        self.assertEqual({len(t) for t in got["opus-mt-de-pl"]["ms"].values()}, {3 * compare.ROUNDS})

    def test_a_build_that_changes_its_mind_is_no_comparison(self) -> None:
        builds = [Fake("published", []), Fake("mkl", [], moody=True)]
        with self.assertRaisesRegex(ValueError, "differently the second time"):
            compare.compare(builds, ["a"], MODELS)

    def test_the_wheel_is_also_compared_with_itself(self) -> None:
        names = ["published", "mkl", "published-again", "published-native", "mkl-native"]
        calls: list[str] = []
        got = compare.compare([Fake(n, calls, "de-en" if n.endswith("-native") else "none") for n in names], ["a", "b"], MODELS)["opus-mt-de-en"]
        self.assertEqual({n: len(compare.differing(got, n)) for n in names[1:]}, {"mkl": 0, "published-again": 0, "published-native": 2, "mkl-native": 0})
        self.assertEqual({n: len(t) for n, t in got["ms"].items()}, {"published": 4, "mkl": 4, "published-again": 2, "published-native": 2, "mkl-native": 2})

    def test_a_lost_placeholder_is_counted_and_marked(self) -> None:
        self.assertTrue(compare.keeps("[1] bis [2]", "von [ 2 ] [1]"))
        self.assertFalse(compare.keeps("[1] bis [2]", "[1]"))
        self.assertFalse(compare.keeps("[1]", "[1] [1]"))
        run = a_run(models={"opus-mt-de-en": {"src": "de"}})
        run["models"]["opus-mt-de-en"] |= {"asked": ["[1]|x"], "out": {"published": ["[1]"], "mkl": ["-"], "onednn": ["[1]"]}}
        self.assertIn("| [1]\\|x | [1] | - **(placeholder lost)** | [1] |", compare.report(run))
        self.assertEqual(compare.total([run])["amd64"]["opus-mt-de-en"]["lost"], {"published": 0, "mkl": 1, "onednn": 0})

    def test_a_run_that_ends_early_has_a_result(self) -> None:
        class Slow(Fake):
            def ask(self, model: str = "", text: str = "") -> dict:
                if model == "opus-mt-de-pl":
                    time.sleep(30)
                return super().ask(model, text)
        class Crashed(Fake):
            def ask(self, model: str = "", text: str = "") -> dict:
                if text == "b":
                    raise RuntimeError("mkl ended with -11")
                return super().ask(model, text)
        for last, why, lasting in ((Slow("mkl", []), "the 1 seconds were over", False), (Crashed("mkl", []), "mkl ended with -11", True),
                                   (Fake("mkl", [], moody=True), "differently the second time", True)):
            done: dict = {}
            begun: dict = {}
            with contextlib.redirect_stderr(io.StringIO()):
                fault, stays = compare.within(1, lambda b=last, d=done, g=begun: compare.compare([Fake("published", []), b], ["a", "b"], MODELS, d, g))
            self.assertIn(why, fault)
            self.assertEqual(stays, lasting)
            self.assertEqual(list(done), ["opus-mt-de-en"] if isinstance(last, Slow) else [])
            if isinstance(last, Crashed):
                self.assertEqual(compare.so_far(begun), {"opus-mt-de-en": {"asked": ["a"], "out": {"published": ["en:a"], "mkl": ["en:a"]}}})
        run = {**a_run(), "fault": "the time was over", "unfinished": ["opus-mt-x"]}
        self.assertIn("NOT FINISHED: the time was over. Without a result: opus-mt-x.", compare.report(run))

    def test_the_vendor_says_whose_processor_it_is(self) -> None:
        for vendor, name, intel in (("GenuineIntel", "INTEL(R) XEON(R) X", True), ("GenuineIntel", "Intel(R) Xeon(R) X", True),
                                    ("AuthenticAMD", "AMD EPYC, no Intel", False)):
            with tempfile.NamedTemporaryFile("w", encoding="utf-8") as fh:
                fh.write(f"processor\t: 0\nvendor_id\t: {vendor}\nmodel name\t: {name}\nflags\t\t: avx2\n\n" * 2)
                fh.flush()
                self.assertEqual(compare.processor(fh.name), (name, intel))
        self.assertEqual(compare.processor("/nowhere"), (compare.platform.machine(), False))

    def test_a_repeated_part_hides_nothing(self) -> None:
        bad, good = a_run(change="de-en"), a_run()
        for runs in ([bad, good], [good, bad], [a_run(intel=False), bad, good]):
            self.assertEqual(compare.total(runs)["amd64"]["opus-mt-de-en"]["differing"]["onednn"], 2)
        for fault in ("mkl ended with -11", "mkl: two answers"):
            t = compare.total([{**a_run(), "models": {}, "fault": fault, "lasting": True}, good, a_run("arm64", False)])
            self.assertEqual(compare.judge(t, "mkl", 0, MODELS), [f"amd64: {fault}"])
        late = {**a_run(), "models": {}, "fault": "the time was over", "lasting": False}
        self.assertEqual(compare.judge(compare.total([late, good, a_run("arm64", False)]), "mkl", 0, MODELS), [])
        late["begun"] = {"opus-mt-de-en": {"asked": ["a"], "out": {"published": ["x"], "mkl": ["y"], "onednn": ["x"]}}}
        self.assertEqual(compare.judge(compare.total([late, good, a_run("arm64", False)]), "mkl", 0, MODELS),
                         ["amd64: mkl gives 1 other lines, allowed are 0"])
        self.assertIn("| a | x | y | x |", compare.report({**late, "unfinished": ["opus-mt-de-en"]}))

    def test_a_build_that_does_not_start_is_reported(self) -> None:
        with tempfile.TemporaryDirectory() as d, contextlib.redirect_stderr(io.StringIO()):
            old = compare.RUN, compare.PYTHON
            compare.RUN, compare.PYTHON = os.path.join(d, "run.json"), {n: shutil.which("false") for n in compare.PYTHON}
            try:
                machine, compare.platform.machine = compare.platform.machine, lambda: "x86_64"
                self.assertEqual(compare.main_run(["mkl=" + "0" * 64]), 1)
                run = compare.read(compare.RUN)
            finally:
                (compare.RUN, compare.PYTHON), compare.platform.machine = old, machine
        self.assertEqual((run["fault"], run["lasting"], run["wheels"]), ("published ended with 1", True, {"mkl": "0" * 64}))
        self.assertIn("NOT FINISHED: published ended with 1", compare.report(run))

    def test_a_line_that_differs_is_shown_when_it_comes(self) -> None:
        shown = io.StringIO()
        with contextlib.redirect_stderr(shown):
            compare.compare([Fake("published", []), Fake("mkl", [], "de-en")], ["a"], MODELS)
        self.assertEqual(shown.getvalue().count("DIFFERS"), 1)
        self.assertIn("DIFFERS opus-mt-de-en: 'a': published 'en:a', mkl 'en:a!'", shown.getvalue())

    def test_the_library_is_each_builds_own_choice(self) -> None:
        with open(compare.__file__, encoding="utf-8") as fh:
            self.assertNotIn("CT2_USE_MKL", fh.read())

    def test_a_build_that_did_not_answer_every_sentence_is_no_comparison(self) -> None:
        for name in ("published", "onednn"):
            run = a_run()
            run["models"]["opus-mt-de-pl"]["out"][name].pop()
            with self.assertRaisesRegex(ValueError, "onednn did not answer every sentence" if name == "onednn" else "did not answer every sentence"):
                compare.report(run)
            with self.assertRaisesRegex(ValueError, "did not answer every sentence"):
                compare.total([run])

    def test_the_report_shows_every_line_that_differs(self) -> None:
        got = compare.report(a_run(change="de-en"))
        self.assertIn("6 sentences compared in 3 models.", got)
        self.assertIn("| opus-mt-de-en | 2 (2) | 1 (1) | 1 (1) |", got)
        self.assertIn("| opus-mt-de-en | 2 | 0 | 2 |", got)
        self.assertIn("#### opus-mt-de-en: 2 sentences\n\n| Sentence | published | mkl | onednn |\n|-|-|-|-|\n| a | en:a | en:a | en:a! |", got)
        self.assertNotIn("not Intel's", got)
        self.assertIn("not Intel's", compare.report(a_run(intel=False)))
        self.assertNotIn("not Intel's", compare.report(a_run("arm64", intel=False)))

    def test_an_intel_run_counts_alone_and_stays(self) -> None:
        t = compare.total([a_run(change="de-en"), a_run(intel=False), a_run("arm64", False)])
        self.assertEqual(t["amd64"]["opus-mt-de-en"], {"intel": True, "sentences": 2, "differing": {"mkl": 0, "onednn": 2}, "lost": {"published": 0, "mkl": 0, "onednn": 0}, "ratio": {"mkl": 0.5, "onednn": 0.5}})
        t = compare.total([a_run(intel=False, change="de-en")])
        self.assertFalse(t["amd64"]["opus-mt-de-en"]["intel"])
        self.assertIn("| opus-mt-de-en | no | 2 |", compare.total_report(t, []))
        self.assertIn("MKL not compared for: opus-mt-de-en, opus-mt-de-pl, opus-mt-en-ru.**", compare.total_report(t, []).split("###")[0])
        self.assertIn("MKL not compared for: opus-mt-x.**", compare.total_report(compare.total([a_run()]), [], ["opus-mt-x", *MODELS]))
        both = compare.total_report(compare.total([a_run(), a_run(intel=False)]), [], MODELS)
        self.assertNotIn("MKL not compared", both)
        for cpu in ("Intel X", "AMD Y"):
            self.assertIn(f"| opus-mt-de-en | {cpu} | 2 (2) | 1 (1) | 1 (1) |", both)

    def test_a_variant_is_published_only_when_all_is_known_and_alike(self) -> None:
        good = compare.total([a_run(change="de-en"), a_run("arm64", False)])
        self.assertEqual(compare.judge(good, "mkl", 0, MODELS), [])
        self.assertEqual(compare.judge(good, "onednn", 0, MODELS), ["amd64: onednn gives 2 other lines, allowed are 0"])
        self.assertEqual(compare.judge(good, "onednn", 2, MODELS), [])
        self.assertEqual(compare.judge(good, "mkl", 0, {**MODELS, "opus-mt-de-xx": {}}),
                         ["amd64: opus-mt-de-xx was not compared", "arm64: opus-mt-de-xx was not compared"])
        amd = compare.total([a_run(intel=False), a_run("arm64", False)])
        self.assertEqual(len(compare.judge(amd, "mkl", 0, MODELS)), 3)
        arm = compare.total([a_run(), a_run("arm64", False, "en-ru")])
        self.assertEqual(compare.judge(arm, "mkl", 0, MODELS), ["arm64: ruy gives 2 other lines, allowed are 0"])
        lost = copy.deepcopy(good)
        del lost["amd64"]["opus-mt-de-pl"]["differing"]["mkl"]
        self.assertEqual(compare.judge(lost, "mkl", 0, MODELS), ["amd64: opus-mt-de-pl was not compared with mkl"])
        self.assertEqual(len(compare.judge(compare.total([]), "mkl", 0, MODELS)), 6)

    def test_a_result_speaks_only_for_the_wheels_it_compared(self) -> None:
        # "Re-run all jobs": the first attempt had an Intel processor and no
        # difference; the second built other wheels, had AMD's, and they differ.
        first, again = a_run(), a_run(intel=False, change="de-en", wheels="2")
        t = compare.total([first, again, a_run("arm64", False)])
        self.assertEqual(t["amd64"]["opus-mt-de-en"]["differing"]["onednn"], 0)  # Intel's alone: this is what misled
        self.assertEqual([w.split(" (")[0] for w in compare.mixed(t)],
                         ["amd64: the runs compared 2 wheels of mkl or do not name them", "amd64: the runs compared 2 wheels of onednn or do not name them"])
        self.assertEqual(compare.judge(t, "onednn", 0, MODELS), compare.mixed(t))
        same = compare.total([first, a_run(intel=False), a_run("arm64", False)])
        self.assertEqual(compare.judge(same, "onednn", 0, MODELS), [])
        unnamed = a_run()
        del unnamed["wheels"]["mkl"]
        self.assertEqual(len(compare.mixed(compare.total([unnamed, a_run("arm64", False)]))), 1)

    def test_the_wheels_to_publish_are_the_compared_ones(self) -> None:
        t = compare.total([a_run(), a_run("arm64", False)])
        with tempfile.TemporaryDirectory() as where:
            def put(name: str, text: str) -> None:
                with open(os.path.join(where, f"ctranslate2-4.5.0+cpu.{name}.1-cp311-cp311-x.whl"), "w", encoding="utf-8") as fh:
                    fh.write(text)
            self.assertEqual(len(compare.other_wheels(t, "onednn", where)), 2)
            put("onednn", "onednn1")
            put("ruy", "ruy1")
            self.assertEqual(compare.other_wheels(t, "onednn", where), [])
            self.assertEqual(compare.other_wheels(t, "mkl", where), ["amd64: expected one wheel of mkl to publish, found 0"])
            put("onednn", "onednn2")
            got = compare.other_wheels(t, "onednn", where)
            self.assertEqual(len(got), 1)
            self.assertRegex(got[0], "^amd64: .* is not the one that was compared$")

    def test_a_limit_is_a_number(self) -> None:
        self.assertEqual(compare.limit_of("12"), 12)
        for bad in ("", "-1", "x", "1 2", "99999"):
            with self.assertRaises(SystemExit):
                compare.limit_of(bad)


if __name__ == "__main__":
    unittest.main()
