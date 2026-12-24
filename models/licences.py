"""Collect the licence texts of Python and of every installed package.

    python licences.py <directory of THIRD_PARTY_LICENSES> <directory to fill>

Runs while the image is built. A wheel brings its texts in its metadata; the two
that bring none (WITHOUT) get theirs from this repository's THIRD_PARTY_LICENSES.
Exit 1 when a package has no text: no image goes out without one it owes.
"""

from __future__ import annotations

import os
import re
import shutil
import sys
import sysconfig
from importlib import metadata

# The wheels that carry no licence file, and the text each is under.
WITHOUT = {"ctranslate2": "ctranslate2.txt", "sentencepiece": "Apache-2.0.txt"}
# A text in a package's own metadata; one it carries for a package inside it has
# a longer path and is taken too, but does not count as its own.
TEXT = re.compile(r"(?:^|/)[^/]+\.dist-info/(?:.*/)?(?:LICEN[CS]E|COPYING|NOTICE)[^/]*$", re.IGNORECASE)
OWN = re.compile(r"^[^/]+\.dist-info/(?:.*/)?(?:LICEN[CS]E|COPYING)[^/]*$", re.IGNORECASE)


def collect(packages, texts: str, out: str) -> list[str]:
    """Copy each package's texts to out/<name>/; the names of those that have none."""
    missing = []
    for dist in packages:
        name = dist.metadata["Name"].lower()
        found = {str(f): str(dist.locate_file(f)) for f in dist.files or [] if TEXT.search(str(f))}
        if name in WITHOUT:
            found[f"{name}.dist-info/LICENSE"] = os.path.join(texts, WITHOUT[name])
        found = {f: at for f, at in found.items() if os.path.isfile(at)}
        if not any(OWN.search(f) for f in found):
            missing.append(name)
            continue
        for f, at in found.items():
            to = os.path.join(out, name, f)
            os.makedirs(os.path.dirname(to), exist_ok=True)
            shutil.copyfile(at, to)
    return missing


def main() -> int:
    texts, out = sys.argv[1:]
    packages = list(metadata.distributions())
    missing = collect(packages, texts, out)
    python = os.path.join(sysconfig.get_path("stdlib"), "LICENSE.txt")
    if os.path.isfile(python):
        os.makedirs(os.path.join(out, "python"), exist_ok=True)
        shutil.copyfile(python, os.path.join(out, "python", "LICENSE.txt"))
    else:
        missing.append("python")
    absent = set(WITHOUT) - {d.metadata["Name"].lower() for d in packages}
    if missing or absent:
        print(f"licences: no text for {sorted(missing)}, not installed {sorted(absent)}", file=sys.stderr)
        return 1
    print(f"licence texts of Python and {len(packages)} packages in {out}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
