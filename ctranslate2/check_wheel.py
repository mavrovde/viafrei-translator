"""Does the wheel hold what it may, and the licence text of all it holds?

    python check_wheel.py onednn|mkl|ruy

It takes no path: build.sh leaves the one wheel in /out, and in LINK the command
CMake linked libctranslate2 with. Exit 1 when
  * that command names a library that is neither one of the variant's (LINKED)
    nor the system's, or misses one of the variant's: so a static library that
    nobody knows cannot get in unseen;
  * something of NVIDIA's CUDA is found in a file, in any variant;
  * the trace a library leaves in a file (MARKS) is found where the variant
    does not hold it, or is missing where it does;
  * the texts are not exactly the files of TEXTS for the variant, or one is
    empty;
  * a binary asks for a system library that is not in SYSTEM.

What it cannot see is code that comes as headers: HEADERS is a list made by
reading the source. build.sh stops when include/ or third_party/ of CTranslate2
hold anything that was not there when that list was made.
"""

from __future__ import annotations

import glob
import re
import shlex
import subprocess
import sys
import tempfile
import zipfile

OUT = "/out/*.whl"
LINK = "/src/CTranslate2/build/CMakeFiles/ctranslate2.dir/link.txt"

FORBIDDEN = {"NVIDIA CUDA": (b"cudart_static", b"cudart_context.cpp", b"libcublas.so")}
# The traces were looked up in the published wheels of 4.5.0, which hold the same libraries.
MARKS = {
    "MKL": b"Intel MKL FATAL ERROR",
    "oneDNN": b"/oneDNN:",
    "cpu_features": b"GetX86Info",
    "OpenBLAS": b"openblas_goto_num_threads_env",
    "ruy": b"_ZN3ruy",
    "cpuinfo": b"cpuinfo_initialize",
    "libgomp": b"libgomp: ",
}
# The archives and libraries each is linked from.
LINKED = {
    "MKL": r"libmkl_(core|intel_ilp64|gnu_thread)\.a",
    "oneDNN": r"libdnnl\.a",
    "cpu_features": r"libcpu_features\.a",
    "OpenBLAS": r"libopenblas\.a",
    "ruy": r"libruy(_\w+)?\.a",
    "cpuinfo": r"lib(cpuinfo|clog)\.a",
    "libgomp": r"libgomp\.so|-lgomp",
}
SYSTEM_LINK = re.compile(r"-l(pthread|dl|m|rt)|lib(pthread|dl|m|rt)\.so")
# Compiled in from headers, in every variant.
HEADERS = {"CTranslate2", "adapted", "spdlog", "fmt", "pybind11", "BS_thread_pool", "mathfun", "half", "nlohmann_json"}
HOLDS = {
    "onednn": HEADERS | {"libgomp", "cpu_features", "oneDNN"},
    "mkl": HEADERS | {"libgomp", "cpu_features", "oneDNN", "MKL"},
    "ruy": HEADERS | {"libgomp", "OpenBLAS", "ruy", "cpuinfo"},
}
# The files each owes; LICENSE where nothing is said.
TEXTS = {
    "adapted": {"LICENSE-PyTorch", "LICENSE-Marian", "LICENSE-oneDNN", "LICENSE-Whisper"},
    "oneDNN": {"LICENSE", "NOTICE-THIRD-PARTY-PROGRAMS"},
    "libgomp": {"COPYING3", "COPYING.RUNTIME", "NOTICE"},
}
SYSTEM = {"libc.so.6", "libm.so.6", "libpthread.so.0", "libdl.so.2", "librt.so.1", "libgcc_s.so.1", "libstdc++.so.6",
          "ld-linux-x86-64.so.2", "ld-linux-aarch64.so.1"}
OWN = re.compile(r"^lib(ctranslate2|gomp)-[0-9a-f]+\.so[0-9.]*$")
TEXT = re.compile(r"^[^/]+\.dist-info/licenses/([^/]+/.+)$")


def needed(content: bytes) -> list[str]:
    """The libraries a binary asks the system for (readelf, of binutils)."""
    with tempfile.NamedTemporaryFile() as fh:
        fh.write(content)
        fh.flush()
        out = subprocess.run(["readelf", "-d", fh.name], capture_output=True, text=True, check=True).stdout
    return [line.split("[", 1)[1].split("]", 1)[0] for line in out.splitlines() if "(NEEDED)" in line]


# The linker's options whose next word is no library that is linked.
WITH_VALUE = {"-soname", "-h", "-rpath", "-rpath-link", "-o", "-z", "-Map", "-dynamic-linker", "--version-script", "--dynamic-list"}


def to_linker(words: list[str]) -> list[str]:
    """The libraries among what the compiler hands on to the linker (-Wl,...)."""
    out, before = [], ""
    for w in words:
        if before in ("-l", "--library") or w.startswith("--library="):
            out.append("-l" + w.rsplit("=", 1)[-1])
        elif before not in WITH_VALUE and w != "-l" and (w.startswith("-l") or not w.startswith("-") and re.search(r"\.(a|so)(\.|$)", w)):
            out.append(w.rsplit("/", 1)[-1])
        before = w
    return out


def libraries(link: str) -> list[str]:
    """Everything a link command names besides its own objects, output and plain flags."""
    out, words = [], shlex.split(link)[1:]
    skip = False
    for w in words:
        if skip or w == "-o":
            skip = not skip
        elif w.startswith("-l"):
            out.append(w)
        elif w.startswith(("-Wl,", "--library=")):
            out += to_linker(w.split(","))
        elif w.startswith("-"):
            out += [n for n in re.split("[/,=]", w) if n.endswith(".a")]
        elif not w.endswith(".o"):
            out.append(w.rsplit("/", 1)[-1])
    return out


def link_faults(variant: str, link: str) -> list[str]:
    seen, out = set(), []
    for name in libraries(link):
        of = next((x for x, rx in LINKED.items() if re.fullmatch(rx, name)), None)
        if of:
            seen.add(of)
        elif not SYSTEM_LINK.fullmatch(name):
            out.append(f"is linked with {name}, which is not known")
    want = HOLDS[variant] & set(LINKED)
    out += [f"is linked with {x}, which {variant} should not hold" for x in sorted(seen - want)]
    return out + [f"is not linked with {x}" for x in sorted(want - seen)]


def faults(variant: str, files: dict[str, bytes], link: str, ask=needed) -> list[str]:
    """What is wrong with a wheel of these files, linked so; empty when nothing is."""
    out = link_faults(variant, link)
    want = HOLDS[variant]
    binaries = {n: c for n, c in files.items() if c.startswith(b"\x7fELF")}
    if not any("libctranslate2" in n for n in binaries):
        out.append("holds no libctranslate2")
    for name, marks in FORBIDDEN.items():
        out += [f"{n} holds {name}" for n, c in binaries.items() if any(m in c for m in marks)]
    found = {name for name, mark in MARKS.items() if any(mark in c for c in binaries.values())}
    out += [f"holds {x}, which {variant} should not" for x in sorted(found - want)]
    out += [f"no trace of {x}" for x in sorted((want & set(MARKS)) - found)]
    owed = {f"{x}/{t}" for x in want for t in TEXTS.get(x, {"LICENSE"})}
    texts = {m.group(1): c for n, c in files.items() if (m := TEXT.match(n))}
    out += [f"no licence text {x}" for x in sorted(owed - {n for n, c in texts.items() if len(c.strip()) > 100})]
    out += [f"a text that {variant} does not owe: {x}" for x in sorted(set(texts) - owed)]
    for n, c in binaries.items():
        out += [f"{n} asks for {lib}" for lib in ask(c) if lib not in SYSTEM and not OWN.match(lib)]
    return out


def main() -> int:
    variant = sys.argv[1] if len(sys.argv) == 2 else ""
    wheels = glob.glob(OUT)
    if variant not in HOLDS or len(wheels) != 1:
        print(f"check_wheel: which of {', '.join(HOLDS)}? And {OUT} must be one wheel, found {len(wheels)}", file=sys.stderr)
        return 2
    path = wheels[0]
    with zipfile.ZipFile(path) as z:
        files = {i.filename: z.read(i) for i in z.infolist() if not i.is_dir()}
    with open(LINK, encoding="utf-8") as fh:
        wrong = faults(variant, files, fh.read())
    for w in wrong:
        print(f"✗ {w}", file=sys.stderr)
    if not wrong:
        print(f"✓ {path}: {', '.join(sorted(HOLDS[variant]))}, each with its licence text")
    return 1 if wrong else 0


if __name__ == "__main__":
    sys.exit(main())
