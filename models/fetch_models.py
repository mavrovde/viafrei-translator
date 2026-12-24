"""Fetch the pinned Opus-MT models, verify every file, convert each to int8.

Runs ONLY in the converter stage of models/Dockerfile, when the image is
built. Never in a test: the tests import `verify_file` and `plan` and hand them bytes.

For each model of models.json:
  * every listed file is downloaded from the hub AT THE PINNED REVISION
    (`/resolve/<40-hex commit>/`), never from a branch;
  * every file must match its pinned sha256 and its size;
  * a lost connection, a time-out and an answer 408, 429 or 5xx are tried again:
    FETCH_TRIES times in all (1 to 10, default 5), after FETCH_WAIT_S seconds (0 to
    60, default 2) and then twice as long each time, at most 60;
  * a mismatch or a missing file is never tried again and stops the build (exit
    1), so an image either carries exactly the pinned weights or does not exist;
  * the verified directory is converted with ct2-transformers-converter
    (--quantization int8) and the source files are deleted;
  * MANIFEST.sha256 lists every verified source file's sha256 and every file
    the conversion wrote, so the smoke can print what the image runs.

Usage: PART=N/M python fetch_models.py
       python fetch_models.py --check

It takes no path: it reads the models.json beside it and writes to /models. The
names in that file become names of directories and files, so a name that could
lead elsewhere, or that a program could take for an option, is refused.

PART takes every M-th model from the N-th on (default 1/1: all of them) and names
the list MANIFEST.N.sha256. --check, for the image, makes one MANIFEST.sha256 of
the parts' lists and stops unless they name every pinned model with its pinned
source files, and every converted file is there with its checksum.
"""

from __future__ import annotations

import glob
import hashlib
import http.client
import json
import os
import re
import shutil
import subprocess
import sys
import time
import urllib.error
import urllib.request

HUB = "https://huggingface.co"
REVISION_LEN = 40
WAIT_MAX_S = 60
MODELS_JSON = os.path.join(os.path.dirname(os.path.abspath(__file__)), "models.json")
OUT_DIR = "/models"
# One part of a path: it begins with a letter or a digit, so it is no option, no "..", and has no "/".
NAME = re.compile(r"[A-Za-z0-9][A-Za-z0-9._-]*")


class VerifyError(Exception):
    """A file that is not the pinned file."""


def verify_file(name: str, content: bytes, spec: dict) -> str:
    """Return the file's sha256 when it is the pinned file, else raise VerifyError."""
    if len(content) != spec["size"]:
        raise VerifyError(f"{name}: {len(content)} bytes, pinned {spec['size']}")
    sha256 = hashlib.sha256(content).hexdigest()
    if "sha256" not in spec:
        raise VerifyError(f"{name}: no hash pinned — refusing an unpinned file")
    if sha256 != spec["sha256"]:
        raise VerifyError(f"{name}: sha256 {sha256}, pinned {spec['sha256']}")
    return sha256


def plan(models: dict) -> list[tuple[str, str, str, dict]]:
    """(model, url, file, spec) for every file to fetch; refuses an unpinned model."""
    out = []
    for name, m in sorted(models["models"].items()):
        for n in (name, *m["files"]):
            if not NAME.fullmatch(n):
                raise VerifyError(f"{n!r} is no plain name")
        rev = m["revision"]
        if len(rev) != REVISION_LEN or any(c not in "0123456789abcdef" for c in rev):
            raise VerifyError(f"{name}: revision {rev!r} is not a 40-hex commit")
        if "pytorch_model.bin" not in m["files"]:
            raise VerifyError(f"{name}: no pytorch_model.bin pinned")
        for f, spec in sorted(m["files"].items()):
            out.append((name, f"{HUB}/{m['repo']}/resolve/{rev}/{f}", f, spec))
    return out


def part_of(names: list[str], part: str) -> list[str]:
    """The models of part "N/M"."""
    n, _, m = part.partition("/")
    if not (n.isdigit() and m.isdigit() and 1 <= int(n) <= int(m)):
        raise VerifyError(f"{part!r} is no part")
    return sorted(names)[int(n) - 1::int(m)]


def lists(paths: list[str]) -> dict[str, str]:
    """The checksum of every file the parts' lists name."""
    listed: dict[str, str] = {}
    for p in paths:
        with open(p, encoding="utf-8") as fh:
            for line in fh.read().splitlines():
                sha, _, name = line.partition("  ")
                if listed.setdefault(name, sha) != sha:
                    raise VerifyError(f"{name}: two parts give two checksums")
    return listed


def check(models: dict, out_dir: str) -> None:
    """Refuse a directory that is not every pinned model, converted; write its one MANIFEST.sha256."""
    parts = sorted(glob.glob(os.path.join(out_dir, "MANIFEST.*.sha256")))
    listed = lists(parts)
    for name, _, f, spec in plan(models):
        sha = listed.get(f"source/{name}/{f}")
        if sha != spec["sha256"]:
            raise VerifyError(f"{name}/{f}: made from {sha}, pinned {spec['sha256']}")
        if f"int8/{name}/model.bin" not in listed:
            raise VerifyError(f"{name}: not converted")
    there = {os.path.relpath(os.path.join(root, f), out_dir) for root, _dirs, names in os.walk(out_dir) for f in names}
    want = {n.removeprefix("int8/") for n in listed if n.startswith("int8/")}
    if there - {os.path.basename(p) for p in parts} != want:
        raise VerifyError(f"files and lists differ: {sorted((there ^ want) - {os.path.basename(p) for p in parts})[:5]}")
    for f in sorted(want):
        with open(os.path.join(out_dir, f), "rb") as fh:
            if hashlib.sha256(fh.read()).hexdigest() != listed[f"int8/{f}"]:
                raise VerifyError(f"{f}: not the converted file")
    for p in parts:
        os.remove(p)
    with open(os.path.join(out_dir, "MANIFEST.sha256"), "w", encoding="utf-8") as fh:
        fh.write("".join(f"{sha}  {n}\n" for n, sha in sorted(listed.items())))


def setting(name: str, default: int, low: int, high: int) -> int:
    """A whole number from the environment, within its limits; empty is the default."""
    text = os.environ.get(name) or str(default)
    if not (text.isascii() and text.isdigit() and low <= int(text) <= high):
        raise SystemExit(f"✗ {name} must be a whole number from {low} to {high}, not {text!r}")
    return int(text)


def passing(e: Exception) -> bool:
    """Whether a later try may go better: the connection failed or ended early, or the hub says it is busy or broken."""
    if isinstance(e, urllib.error.HTTPError):
        return e.code in (408, 429) or e.code >= 500
    return isinstance(e, (OSError, http.client.HTTPException))


def patiently(get, name: str, tries: int, wait: float, sleep=time.sleep) -> bytes:
    """What get answers, tried again after a failure that may pass. What it answers is not looked at here: the hash decides."""
    for n in range(1, tries + 1):
        try:
            return get()
        except Exception as e:
            if n == tries or not passing(e):
                raise
            print(f"  {name}: try {n} of {tries} failed ({type(e).__name__}: {e}), again in {wait:g} s", flush=True)
            sleep(wait)
            wait = min(wait * 2, WAIT_MAX_S)
    raise AssertionError("no try was made")


def fetch(url: str) -> bytes:
    req = urllib.request.Request(url, headers={"User-Agent": "viafrei-translator-build"})
    # The hub, a fixed host.
    with urllib.request.urlopen(req, timeout=600) as r:  # noqa: S310
        return r.read()


def build(models: dict, out_dir: str, part: str) -> None:
    """Fetch, verify and convert the part's models into out_dir."""
    tries, wait = setting("FETCH_TRIES", 5, 1, 10), setting("FETCH_WAIT_S", 2, 0, WAIT_MAX_S)
    os.makedirs(out_dir, exist_ok=True)
    manifest: list[str] = []
    files = plan(models)
    for name in part_of(list(models["models"]), part):
        src = os.path.join(out_dir, "_src", name)
        os.makedirs(src, exist_ok=True)
        for model, url, f, spec in files:
            if model != name:
                continue
            content = patiently(lambda url=url: fetch(url), f"{name}/{f}", tries, wait)
            sha = verify_file(f"{name}/{f}", content, spec)
            with open(os.path.join(src, f), "wb") as fh:
                fh.write(content)
            manifest.append(f"{sha}  source/{name}/{f}")
            print(f"  verified {name}/{f} ({len(content)} bytes)", flush=True)
        dest = os.path.join(out_dir, name)
        subprocess.run(
            ["ct2-transformers-converter", "--model", src, "--output_dir", dest, "--quantization", "int8",
             "--copy_files", "source.spm", "target.spm"],
            check=True,
        )
        shutil.rmtree(src)
        for root, _dirs, names in os.walk(dest):
            for f in sorted(names):
                p = os.path.join(root, f)
                with open(p, "rb") as fh:
                    manifest.append(f"{hashlib.sha256(fh.read()).hexdigest()}  int8/{os.path.relpath(p, out_dir)}")
        print(f"✓ {name}@{models['models'][name]['revision'][:12]} converted to int8", flush=True)
    shutil.rmtree(os.path.join(out_dir, "_src"), ignore_errors=True)
    number = int(part.partition("/")[0])  # part_of has read it
    with open(os.path.join(out_dir, f"MANIFEST.{number}.sha256"), "w", encoding="utf-8") as fh:
        fh.write("".join(f"{line}\n" for line in manifest))


def main() -> int:
    if sys.argv[1:] not in ([], ["--check"]):
        print("usage: fetch_models.py [--check]", file=sys.stderr)
        return 2
    with open(MODELS_JSON, encoding="utf-8") as fh:
        models = json.load(fh)
    if sys.argv[1:]:
        check(models, OUT_DIR)
    else:
        build(models, OUT_DIR, os.environ.get("PART") or "1/1")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except VerifyError as e:
        print(f"✗ model pin violated: {e}", file=sys.stderr)
        sys.exit(1)
