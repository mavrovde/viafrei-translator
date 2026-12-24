"""May everybody see this image? CI and the release run it before anything is pushed.

    docker save <image> | python3 scripts/image_public.py

It reads every file of every layer, because everybody can read a file that a
later layer deletes, and every JSON file beside the layers: the image's
settings, labels and history.

Everything published here can be read by anyone and is never taken back. So a
fault is: a key or a password; an address of a private network; a host of
viafrei.de, a repository or a name "viafrei-..." that is not on the lists below
(they hold what is public, so that nothing private has to be named here); a path
of somebody's own computer; a file that keeps credentials. It also wants LICENSE
and NOTICE, and the copyright text of every Debian package.

A fault is named by its kind and place and never printed in full, for this log is
public too. Exit 1 with a fault, 2 when there is nothing to read.
"""

from __future__ import annotations

import os
import re
import sys
import tarfile

HOSTS = {"www", "api", "mcp", "status"}
REPOSITORIES = {"viafrei-" + x for x in ("api", "mcp", "web", "database", "status", "translator")}
# Packages of this repository, and names its own files give to things.
NAMES = REPOSITORIES | {"viafrei-translator-service", "viafrei-translator-models", "viafrei-translator-build"}
SECRETS = {
    "a private key": re.compile(rb"-----BEGIN [A-Z ]*PRIVATE KEY-----\s+[A-Za-z0-9+/=]{40}"),
    "a token of GitHub": re.compile(rb"\b(gh[pousr]_[A-Za-z0-9]{36}|github_pat_[A-Za-z0-9_]{60})"),
    "a token of a service": re.compile(rb"\b(hf_[A-Za-z0-9]{34}|npm_[A-Za-z0-9]{36}|AKIA[0-9A-Z]{16}|xox[abpr]-[0-9A-Za-z-]{20}|eyJ[\w-]{16,}\.eyJ[\w-]{16,}\.[\w-]{20})"),
    # Not the example in the documentation of urllib3, which pip brings along.
    "a password in an address": re.compile(rb"\b(postgres(ql)?|https?|redis)://(?!username:password@)[\w.-]+:[\w!#$%&*+.-]{6,}@[\w.-]+\.[a-z]{2,}"),
}
# Bounded, for a library of 70 MB has long rows of letters.
HOST = re.compile(rb"(?<![a-z0-9.-])([a-z0-9.-]{1,80})\.viafrei\.de\b")
# Not what GitHub's API has below the account itself (users/<name>/followers), which is in every provenance.
REPOSITORY = re.compile(rb"(?<!users/)\bmavrovde/([A-Za-z0-9_.-]*[A-Za-z0-9])")
NAME = re.compile(rb"\bviafrei-[a-z0-9]+(?:-[a-z0-9]+)*")
OWN_COMPUTER = re.compile(rb"/Users/[A-Za-z]|[A-Z]:\\Users\\")
CLUSTER = re.compile(rb"\.svc\.cluster\.local\b")
NETWORK = re.compile(rb"(?<![\d.])(10(?:\.\d{1,3}){3}|192\.168(?:\.\d{1,3}){2}|172\.(?:1[6-9]|2\d|3[01])(?:\.\d{1,3}){2})(?![\d.])")
# The networks as such, in the standard library of Go.
RANGES = {b"10.0.0.0", b"172.16.0.0", b"192.168.0.0"}
SET = re.compile(rb'"([A-Z0-9_]*(?:TOKEN|SECRET|PASSWORD|PASSWD|CREDENTIAL|KEY)[A-Z0-9_]*)=([^"]+)"')
NO_SECRET = {b"GPG_KEY"}  # the public key that signs Python's releases

KEEPS_SECRETS = re.compile(r"(^|/)(\.env(\..*)?|\.git|\.netrc|\.npmrc|\.pypirc|\.pgpass|\.bash_history|id_(rsa|ed25519|ecdsa)|kubeconfig|\.docker/config\.json|\.ssh/.+|\.kube/.+)$")
OWN = ("licenses/LICENSE", "licenses/NOTICE")
# Debian's, Python's and the packages' own files. Everybody has them already, and
# they hold keys for their tests and paths as examples: there only what is of
# ViaFrei, a token or a password is looked for.
OF_OTHERS = ("usr/", "etc/security/", "etc/ssl/")
# Weights and vocabularies: numbers, in which anything may turn up by chance.
NUMBERS = (".bin", ".spm")
DELETED = re.compile(r"^(licenses|usr/share/doc)/(.*/)?\.wh\.|^(usr/(share/)?)?\.wh\.(licenses|share|doc|usr)$")
DOC = re.compile(r"^usr/share/doc/([^/]+)(/copyright)?$")


def text_faults(content: bytes, ours: bool = True) -> list[str]:
    """What must not be public in it, each named by its kind."""
    out = [f"holds {kind}" for kind, rx in SECRETS.items() if (ours or kind != "a private key") and rx.search(content)]
    if ours and OWN_COMPUTER.search(content):
        out.append("holds a path of somebody's computer")
    if CLUSTER.search(content):
        out.append("holds a host inside a cluster")
    named = (("host", HOST, HOSTS), ("repository", REPOSITORY, NAMES), ("name", NAME, NAMES)) if b"viafrei" in content or b"mavrovde" in content else ()
    for what, rx, public in named:
        n = len({m.group(m.lastindex or 0).decode().removesuffix(".git") for m in rx.finditer(content)} - public)
        if n:
            out.append(f"holds a {what} that is not on the list of public ones ({n} different)")
    if ours and any(m.group(1) not in RANGES for m in NETWORK.finditer(content)):
        out.append("holds an address of a private network")
    out += [f"sets {m.group(1).decode()}" for m in SET.finditer(content) if m.group(1) not in NO_SECRET]
    return out


def packages_in(path: str, content: bytes) -> list[str]:
    """The Debian packages that this file of dpkg names."""
    if path == "var/lib/dpkg/status" or path.startswith("var/lib/dpkg/status.d/") and not path.endswith(".md5sums"):
        return re.findall(r"^Package: (.+)$", content.decode("utf-8", "replace"), re.MULTILINE)
    return []


class Papers:
    """The licence papers of an image, gathered while its files go by."""

    def __init__(self) -> None:
        self.packages: set[str] = set()
        self.texts: set[str] = set()
        self.links: dict[str, str] = {}
        self.own: set[str] = set()
        self.deleted: list[str] = []

    def see(self, path: str, member: tarfile.TarInfo) -> None:
        doc = DOC.match(path)
        if DELETED.search(path):
            self.deleted.append(path)
        elif doc and member.issym():
            self.links[doc.group(1)] = member.linkname
        elif doc and doc.group(2) and member.isfile():
            self.texts.add(doc.group(1))
        elif path in OWN and member.size:
            self.own.add(path)

    def missing(self) -> list[str]:
        # The texts of some packages are those of another one they link to.
        there = self.texts | {p for p, to in self.links.items() if os.path.basename(to.removesuffix("/copyright")) in self.texts}
        return [f"{p}: a layer deletes licence texts" for p in self.deleted] + [f"no {p}" for p in OWN if p not in self.own] + [f"no copyright text of the Debian package {p}" for p in sorted(self.packages - there)]


def file_faults(tar: tarfile.TarFile, papers: Papers) -> tuple[list[str], int]:
    """The faults of all files of one layer, and how many files there were."""
    out: list[str] = []
    n = 0
    for member in tar:
        path = member.name.removeprefix("./").strip("/")
        papers.see(path, member)
        if KEEPS_SECRETS.search(path):
            out.append(f"{path}: a file that keeps credentials or a history")
        if not member.isfile():
            continue
        n += 1
        if not path.endswith(NUMBERS):
            content = tar.extractfile(member).read()
            papers.packages |= set(packages_in(path, content))
            out += [f"{path}: {f}" for f in text_faults(content, not path.startswith(OF_OTHERS))]
    return out, n


def layer_faults(archive: tarfile.TarFile) -> tuple[list[str], int]:
    """The faults of every layer and every JSON file of an image's archive, and how many files the layers hold."""
    out: list[str] = []
    n, papers = 0, Papers()
    for member in archive:
        if not member.isfile() or not member.size:
            continue
        name, blob = member.name[-12:], archive.extractfile(member)
        head = blob.peek(512)[:512]
        if head[:2] == b"\x1f\x8b" or head[257:262] == b"ustar":
            with tarfile.open(fileobj=blob, mode="r|*") as layer:
                found, files = file_faults(layer, papers)
            out += [f"layer {name}: {f}" for f in found]
            n += files
        elif head.lstrip()[:1] in (b"{", b"["):
            out += [f"{name}: {f}" for f in text_faults(blob.read())]
        elif member.size > 10240 or blob.read().strip(b"\0"):  # an empty layer is zeros; else not passed over: what cannot be read may hold anything
            out.append(f"{name}: neither a layer nor JSON, so nobody has looked at it")
    return out + papers.missing(), n


def main() -> int:
    with tarfile.open(fileobj=sys.stdin.buffer, mode="r|") as archive:
        wrong, n = layer_faults(archive)
    if not n:
        print("image_public: no file in any layer", file=sys.stderr)
        return 2
    for w in wrong:
        print(f"✗ {w}", file=sys.stderr)
    if not wrong:
        print(f"✓ nothing in it that may not be public, and every licence text is there ({n} files)")
    return 1 if wrong else 0


if __name__ == "__main__":
    sys.exit(main())
