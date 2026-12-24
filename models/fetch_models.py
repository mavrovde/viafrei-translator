"""Fetch the pinned Opus-MT models, verify every file, convert each to int8.

Runs ONLY in the converter stage of models/Dockerfile, when the image is
built. Never in a test: the tests import `verify_file` and `plan` and hand them bytes.

For each model of models.json:
  * every listed file is downloaded from the hub AT THE PINNED REVISION
    (`/resolve/<40-hex commit>/`), never from a branch;
  * an LFS file must match the sha256 the hub records, any other file its git
    blob sha1 (sha1 of b"blob <size>\\0" + content), and its size;
  * a mismatch, a missing file or an extra-short read stops the build (exit 1),
    so an image either carries exactly the pinned weights or does not exist;
  * the verified directory is converted with ct2-transformers-converter
    (--quantization int8) and the source files are deleted;
  * MANIFEST.sha256 lists every verified source file's sha256 and every file
    the conversion wrote, so the smoke can print what the image runs.

Usage: python fetch_models.py models.json OUT_DIR
"""

from __future__ import annotations

import hashlib
import json
import os
import shutil
import subprocess
import sys
import urllib.request

HUB = "https://huggingface.co"
REVISION_LEN = 40


class VerifyError(Exception):
    """A file that is not the pinned file."""


def git_blob_sha1(content: bytes) -> str:
    return hashlib.sha1(b"blob %d\0" % len(content) + content).hexdigest()


def verify_file(name: str, content: bytes, spec: dict) -> str:
    """Return the file's sha256 when it is the pinned file, else raise VerifyError."""
    if len(content) != spec["size"]:
        raise VerifyError(f"{name}: {len(content)} bytes, pinned {spec['size']}")
    sha256 = hashlib.sha256(content).hexdigest()
    if "sha256" in spec:
        if sha256 != spec["sha256"]:
            raise VerifyError(f"{name}: sha256 {sha256}, pinned {spec['sha256']}")
    elif "git_blob_sha1" in spec:
        blob = git_blob_sha1(content)
        if blob != spec["git_blob_sha1"]:
            raise VerifyError(f"{name}: git blob {blob}, pinned {spec['git_blob_sha1']}")
    else:
        raise VerifyError(f"{name}: no hash pinned — refusing an unpinned file")
    return sha256


def plan(models: dict) -> list[tuple[str, str, str, dict]]:
    """(model, url, file, spec) for every file to fetch; refuses an unpinned model."""
    out = []
    for name, m in sorted(models["models"].items()):
        rev = m["revision"]
        if len(rev) != REVISION_LEN or any(c not in "0123456789abcdef" for c in rev):
            raise VerifyError(f"{name}: revision {rev!r} is not a 40-hex commit")
        if "pytorch_model.bin" not in m["files"]:
            raise VerifyError(f"{name}: no pytorch_model.bin pinned")
        for f, spec in sorted(m["files"].items()):
            out.append((name, f"{HUB}/{m['repo']}/resolve/{rev}/{f}", f, spec))
    return out


def fetch(url: str) -> bytes:
    req = urllib.request.Request(url, headers={"User-Agent": "viafrei-translator-build"})
    with urllib.request.urlopen(req, timeout=600) as r:  # noqa: S310 — the hub, fixed host
        return r.read()


def main(argv: list[str]) -> int:
    if len(argv) != 3:
        print("usage: fetch_models.py models.json OUT_DIR", file=sys.stderr)
        return 2
    with open(argv[1], encoding="utf-8") as fh:
        models = json.load(fh)
    out_dir = argv[2]
    os.makedirs(out_dir, exist_ok=True)
    manifest: list[str] = []
    files = plan(models)
    for name in sorted(models["models"]):
        src = os.path.join(out_dir, "_src", name)
        os.makedirs(src, exist_ok=True)
        for model, url, f, spec in files:
            if model != name:
                continue
            content = fetch(url)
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
    with open(os.path.join(out_dir, "MANIFEST.sha256"), "w", encoding="utf-8") as fh:
        fh.write("\n".join(manifest) + "\n")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main(sys.argv))
    except VerifyError as e:
        print(f"✗ model pin violated: {e}", file=sys.stderr)
        sys.exit(1)
