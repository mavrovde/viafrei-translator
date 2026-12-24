"""Collect the licence texts of Python and of every installed package.

    python licences.py

It takes no path: the texts of this repository lie in /licenses/THIRD_PARTY_LICENSES,
and it fills /licenses/packages. A package that names a file outside its own directory there is refused.

Runs while the image is built. A wheel brings its texts in its metadata, the
CTranslate2 built here (ctranslate2/) also those of all it holds; the one that
brings none (WITHOUT) gets its texts from this repository's THIRD_PARTY_LICENSES.
Exit 1 when a package has no text: no image goes out without one it owes.
With RELEASE=1 in the environment also when CTranslate2 holds NVIDIA's CUDA runtime, whose terms
allow it only on systems with NVIDIA's graphics cards, or cannot be looked into.
"""

from __future__ import annotations

import os
import re
import shutil
import sys
import sysconfig
from importlib import metadata

# The wheels that carry no licence file, and the texts they owe: their own first,
# then those of the libraries compiled into them. CTranslate2 as published is one
# too and is not here: with it in place of our own, the build stops.
WITHOUT = {
    "sentencepiece": ["Apache-2.0.txt", "sentencepiece/absl.txt", "sentencepiece/darts_clone.txt",
                      "sentencepiece/esaxx.txt", "sentencepiece/protobuf-lite.txt"],
}
# A text in a package's own metadata; one it carries for a package inside it has
# a longer path and is taken too, but does not count as its own.
TEXT = re.compile(r"(?:^|/)[^/]+\.dist-info/(?:.*/)?(?:LICEN[CS]E|COPYING|NOTICE)[^/]*$", re.IGNORECASE)
OWN = re.compile(r"^[^/]+\.dist-info/(?:.*/)?(?:LICEN[CS]E|COPYING)[^/]*$", re.IGNORECASE)

TEXTS, OUT = "/licenses/THIRD_PARTY_LICENSES", "/licenses/packages"

# What the static CUDA runtime leaves in a library: its symbols, its file names.
CUDA = (b"cudart_static", b"cudart_context.cpp")


def cuda_runtime(packages) -> str | None:
    """Why CTranslate2 must not be released, or None."""
    libraries = [str(d.locate_file(f)) for d in packages if d.metadata["Name"].lower() == "ctranslate2"
                 for f in d.files or [] if "libctranslate2" in os.path.basename(str(f))]
    if not libraries:
        return "no library of ctranslate2 found to look into"
    for path in libraries:
        with open(path, "rb") as fh:
            content = fh.read()
        if any(mark in content for mark in CUDA):
            return f"{os.path.basename(path)} holds NVIDIA's CUDA runtime"
    return None


def texts_of(dist, name: str, texts: str) -> tuple[dict[str, str], list[str]]:
    """Where each text of a package lies, by the place it gets; and the texts of WITHOUT that are not there."""
    found = {str(f): str(dist.locate_file(f)) for f in dist.files or [] if TEXT.search(str(f))}
    absent = []
    for i, text in enumerate(WITHOUT.get(name, [])):
        at = os.path.join(texts, text)
        if not os.path.isfile(at):
            absent.append(f"{name} ({text})")
        found[f"{name}.dist-info/LICENSE" + (f"-{os.path.basename(text)}" if i else "")] = at
    return {f: at for f, at in found.items() if os.path.isfile(at)}, absent


def collect(packages, texts: str, out: str) -> list[str]:
    """Copy each package's texts to out/<name>/; the names of those that have none."""
    missing = []
    for dist in packages:
        name = dist.metadata["Name"].lower()
        found, absent = texts_of(dist, name, texts)
        missing += absent
        if not any(OWN.search(f) for f in found):
            missing.append(name)
            continue
        home = os.path.realpath(os.path.join(out, name))
        for f, at in found.items():
            to = os.path.realpath(os.path.join(home, f))
            if not to.startswith(home + os.sep):
                raise ValueError(f"{name} names a text outside its directory: {f}")
            os.makedirs(os.path.dirname(to), exist_ok=True)
            shutil.copyfile(at, to)
    return missing


def main() -> int:
    if len(sys.argv) > 1:
        print("licences: takes no arguments", file=sys.stderr)
        return 2
    packages = list(metadata.distributions())
    why = cuda_runtime(packages)
    if why:
        print(f"licences: not for a release: {why}", file=sys.stderr)
        if os.environ.get("RELEASE"):
            return 1
    missing = collect(packages, TEXTS, OUT)
    python = os.path.join(sysconfig.get_path("stdlib"), "LICENSE.txt")
    if os.path.isfile(python):
        os.makedirs(os.path.join(OUT, "python"), exist_ok=True)
        shutil.copyfile(python, os.path.join(OUT, "python", "LICENSE.txt"))
    else:
        missing.append("python")
    absent = set(WITHOUT) - {d.metadata["Name"].lower() for d in packages}
    if missing or absent:
        print(f"licences: no text for {sorted(missing)}, not installed {sorted(absent)}", file=sys.stderr)
        return 1
    print(f"licence texts of Python and {len(packages)} packages in {OUT}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
