"""Do the translation models leave a workflow only with their credits?

    python3 scripts/no_model_uploads.py

Everybody may have the converted models, and their licences ask that the authors'
names, the change and the licence go along (NOTICE). The images carry all that,
the parts of the release too; an artifact, a cache or a file of a release would
be the bare model. So a step may upload only what is on the lists below, each a
kind of file that is no model, and every image a workflow pushes goes to one of
this repository's two packages, by the one form below: never to another package
of the owner. Only known actions are used: no action of this repository, no
workflow called by another. The shell scripts beside may push to a registry on
the same machine alone.

Exit 1 with every step that does more. It reads the files as text (the standard
library has no YAML), so it wants the form the workflows have, and what it cannot
read is a fault too. Exit 2 when it finds no workflow.
"""

from __future__ import annotations

import glob
import os
import re
import sys

# What an artifact may be: wheels, reports, checksums, digests, scans, translations of the test sentences.
FILE = re.compile(r"^[\w./*${} -]+\.(whl|json|md|sha256|digest|sarif)$")
# The actions that may be used. A new one is added after a look at what it uploads.
KNOWN = {"actions/attest-build-provenance", "actions/checkout", "actions/dependency-review-action", "actions/download-artifact",
         "actions/setup-go", "actions/upload-artifact", "anchore/sbom-action", "docker/build-push-action", "docker/login-action",
         "docker/setup-buildx-action", "docker/setup-qemu-action", "github/codeql-action/analyze", "github/codeql-action/init",
         "github/codeql-action/upload-sarif", "golangci/golangci-lint-action", "ossf/scorecard-action", "sigstore/cosign-installer",
         "googleapis/release-please-action"}  # the last writes the changelog and a draft, no files
# The build cache may keep the libraries below CTranslate2; those builds see no model.
CACHED_CONTEXTS = {"ctranslate2"}
ROOT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..")
WORKFLOWS = os.path.join(ROOT, ".github", "workflows")
RELEASED = {
    'gh release create "$TAG" --draft --verify-tag --title "viafrei-translator $VERSION" --generate-notes > /dev/null',
    'gh release create "$RELEASE" --target "$SHA" --prerelease --latest=false --title "$RELEASE" --notes-file notes.md found/*.whl found/SHA256SUMS',
}
# Where images may go, and the one form of a build that pushes.
PACKAGES = {"ghcr.io/mavrovde/viafrei-translator-service", "ghcr.io/mavrovde/viafrei-translator-models"}
PUSH = re.compile(r"^type=image,name=(.+),push-by-digest=true,name-canonical=true,push=true$")
NO_PUSH = re.compile(r"^type=(local|docker|oci|cacheonly)(,dest=[\w./-]+)?$")
# A push by hand, and its two exceptions: the tags of a release, which the lines
# before keep to the two packages, and the registry of parts-image.test.sh.
BY_HAND = re.compile(r"\bdocker\s+(\w+\s+)?push\b|--push\b|\bpush=|type=registry|\bimagetools\s+create\b|\bbuildx\s+bake\b"
                     r"|\b(crane|skopeo|oras|regctl|podman|buildah|buildctl|nerdctl|kaniko)\b")
TAGS = 'docker buildx imagetools create "${args[@]}" "$image@$digest"'
TAGS_FOR = ("for name in viafrei-translator-service viafrei-translator-models; do",
            'image="$REGISTRY/$name" digest=$(cat "digests/$name.digest")',
            'for t in "${tags[@]}"; do args+=(-t "$image:$t"); done')
LOCAL = '--output "type=image,name=localhost:$port/part,push-by-digest=true,name-canonical=true,push=true" \\'


def steps(text: str) -> list[str]:
    """Each step's lines, comments left out."""
    lines = [x for x in text.split("\n") if not x.lstrip().startswith("#")]
    out: list[list[str]] = []
    for x in lines:
        if x.startswith("      - "):
            out.append([x])
        elif out and (x.startswith("       ") or not x.strip()):
            out[-1].append(x)
        elif x.strip():
            out.append([])  # a line between the steps ends the last one
    return ["\n".join(s) for s in out if s]


def value(step: str, key: str) -> list[str] | None:
    """The lines of `key:` in a step, or None without that key."""
    m = re.search(rf"^( +){key}: *(.*)$", step, re.MULTILINE)
    if not m:
        return None
    if m.group(2) not in ("|", ">", "|-", ">-"):
        return [m.group(2).split(" #")[0].strip().strip("\"'")]
    out = []
    for line in step[m.end():].split("\n")[1:]:
        if line.strip() and not line.startswith(m.group(1) + " "):
            break
        if line.strip():
            out.append(line.strip())
    return out


def plain(text: str) -> str:
    return "\n".join(x for x in text.split("\n") if not x.lstrip().startswith("#"))


def jobs(text: str) -> list[str]:
    after = re.split(r"^jobs:.*$", plain(text), maxsplit=1, flags=re.MULTILINE)
    return re.split(r"^ {2}[\w-]+: *$", after[1], flags=re.MULTILINE)[1:] if len(after) == 2 else []


def targets(job: str, name: str) -> set[str]:
    """What the name of an image in a job can stand for; what is not known stays as it is written."""
    def every(key: str, where: str) -> list[str]:
        found = re.findall(rf"^ +(?:- )?{key}: *(.+?)(?: +#.*)?$", where, re.MULTILINE)
        return [v.strip().strip("\"'") for x in found for v in (x[1:-1].split(",") if x.startswith("[") else [x])]
    names = every("IMAGE", job) if name == "${{ env.IMAGE }}" else [name]
    return {n.replace("${{ matrix.image }}", i) for n in names for i in (every("image", job.split("\n    steps:")[0]) if "matrix.image" in n else [""])}


def built(job: str, step: str) -> list[str]:
    """What is wrong with where docker/build-push-action puts an image."""
    out = []
    if value(step, "push") not in (None, ["false"]):
        out.append("pushes with `push:`; the form is outputs with push-by-digest")
    for x in [x for key in ("outputs", "output") for x in value(step, key) or []]:
        m = PUSH.match(x)
        names = targets(job, m.group(1)) if m else set()
        if m and (not names or names - PACKAGES):
            out.append(f"pushes to {', '.join(sorted(names)) or m.group(1)}, which is not one of this repository's packages")
        elif not m and not NO_PUSH.match(x):
            out.append(f"has an output that is not known: {x}")
    return out


def pushes(text: str) -> list[str]:
    """Every image goes to a package of this repository."""
    out = []
    for job in jobs(text):
        if re.search(r"^ {4}[\"']?uses[\"']? *:", job, re.MULTILINE):
            out.append("calls another workflow, which this check does not follow")
        for step in steps(job):
            if re.search(r"\b(IMAGE|REGISTRY)=", step):
                out.append("sets IMAGE or REGISTRY anew in a step")
            if "docker/build-push-action@" in step:
                out += built(job, step)
            else:
                out += [f"pushes by hand: {x}" for x in by_hand(step) if x != TAGS or not tags_stay_here(text, step)]
    return out


def by_hand(text: str) -> list[str]:
    """The commands that push; one written over several lines counts as one, but shows as its own line when that says it all."""
    out = [re.sub(r"^\s*(- )?(run: *)?", "", x) for x in text.split("\n") if BY_HAND.search(x)]
    if not out:
        joined = re.sub(r"\\\n\s*", " ", text)
        out = [x.strip() for x in joined.split("\n") if BY_HAND.search(x)]
    return out


def tags_stay_here(text: str, step: str) -> bool:
    lines = [x.strip() for x in step.split("\n")]
    at = [lines.index(x) if lines.count(x) == 1 else -1 for x in (*TAGS_FOR, TAGS)]
    others = [x for x in lines if re.search(r"\b(image|name|digest|args)\+?=", x) and x not in TAGS_FOR and x != "args=()"]
    return (-1 not in at and at == sorted(at) and not others
            and re.findall(r"^ *REGISTRY: (.*)$", text, re.MULTILINE) == ["ghcr.io/mavrovde"])


def used(step: str) -> list[str]:
    """What is wrong with the action a step uses."""
    uses = re.search(r"^ +(?:- )?uses: *[\"']?([^@\s\"']+)", step, re.MULTILINE)
    action = uses.group(1) if uses else ""
    if action == "actions/upload-artifact":
        paths = value(step, "path")
        if not paths:
            return ["an artifact without a path that can be read"]
        return [f"uploads {p}, which can hold a model" for p in paths if not FILE.match(p)]
    if action and action not in KNOWN:
        return [f"uses {action}, which is not on the list of known actions"]
    return []


def line_faults(line: str) -> list[str]:
    out = []
    if re.search(r"\bgh release (create|upload)\b", line) and re.sub(r"^\s*(run: *)?", "", line) not in RELEASED:
        out.append(f"puts files into a release: {line.strip()}")
    if (re.search(r"ACTIONS_(RUNTIME|CACHE|RESULTS)_|\bgh (gist|cache)\b|uploads\.github\.com", line)
            or re.search(r"\b(curl|wget)\b", line) and re.search(r"-T|--upload-file|--data-binary|--post-file", re.split(r"\b(?:curl|wget)\b", line, maxsplit=1)[1])):
        out.append(f"may upload by hand: {line.strip()}")
    return out


def faults(text: str) -> list[str]:
    out = pushes(text)
    found = steps(text)
    for step in found:
        out += used(step)
        if "cache-to" in step and (value(step, "context") or [""])[0] not in CACHED_CONTEXTS:
            out.append("keeps a build in the cache that is not CTranslate2's")
        for line in step.split("\n"):
            out += line_faults(line)
    # Nothing the steps above did not see.
    for word in ("upload-artifact@", "build-push-action@", "cache-to", "gh release create", "gh release upload"):
        if plain(text).count(word) != sum(s.count(word) for s in found):
            out.append(f"{word!r} outside a step that can be read")
    called = re.findall(r"(?:^|[\s{,])[\"']?uses[\"']? *:", plain(text))
    if len(called) != sum(1 for s in found if re.search(r"^ +(?:- )?uses: ", s, re.MULTILINE)):
        out.append("'uses' outside a step that can be read")
    # The record of a build is an artifact that the action uploads by itself.
    if "docker/build-push-action@" in text and not re.search(r'^ {2}DOCKER_BUILD_RECORD_UPLOAD: "?false"?$', text, re.MULTILINE):
        out.append("lets docker/build-push-action upload its record (env DOCKER_BUILD_RECORD_UPLOAD: false)")
    return out


def main() -> int:
    if len(sys.argv) > 1:
        print("no_model_uploads: takes no arguments", file=sys.stderr)
        return 2
    names = sorted(n for n in os.listdir(WORKFLOWS) if n.endswith((".yml", ".yaml")))
    if not names:
        print(f"no_model_uploads: no workflow in {WORKFLOWS}", file=sys.stderr)
        return 2
    wrong = []
    for name in names:
        with open(os.path.join(WORKFLOWS, name), encoding="utf-8") as fh:
            wrong += [f"{name}: {f}" for f in faults(fh.read())]
    scripts = [p for d in ("scripts", "ctranslate2", "models") for p in sorted(glob.glob(os.path.join(ROOT, d, "*.sh")))]
    for path in [*scripts, os.path.join(ROOT, "Makefile")]:
        with open(path, encoding="utf-8") as fh:
            wrong += [f"{os.path.relpath(path, ROOT)}: pushes by hand: {x}" for x in by_hand(plain(fh.read())) if x != LOCAL]
    for w in wrong:
        print(f"✗ {w}", file=sys.stderr)
    if not wrong:
        print(f"✓ no upload of {len(names)} workflows can hold a model, and images go to the two packages alone")
    return 1 if wrong else 0


if __name__ == "__main__":
    sys.exit(main())
