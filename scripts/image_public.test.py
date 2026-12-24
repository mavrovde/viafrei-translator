"""Tests of image_public.py: everything that must not be public, planted. scripts/models.test.sh runs them."""

from __future__ import annotations

import io
import os
import sys
import tarfile
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import image_public as check  # noqa: E402

# In pieces, so that no search for secrets takes it for one.
KEY = "-----BEGIN " + "PRIVATE KEY-----"
STATUS = "Package: base-files\nVersion: 1\n\nPackage: libgcc-s1\nVersion: 2\n"
GOOD = {"licenses/LICENSE": "x", "licenses/NOTICE": "x", "app/server.py": "see https://github.com/mavrovde/viafrei-translator.git, https://www.viafrei.de",
        "var/lib/dpkg/status": STATUS, "usr/share/doc/base-files/copyright": "x", "usr/share/doc/gcc-12-base/copyright": "x"}


def image(files: dict, link: str = "gcc-12-base") -> tarfile.TarFile:
    raw = io.BytesIO()
    with tarfile.open(fileobj=raw, mode="w") as tar:
        for name, content in files.items():
            info = tarfile.TarInfo(name)
            info.size = len(content.encode())
            tar.addfile(info, io.BytesIO(content.encode()))
        info = tarfile.TarInfo("usr/share/doc/libgcc-s1")
        info.type, info.linkname = tarfile.SYMTYPE, link
        tar.addfile(info)
    raw.seek(0)
    return tarfile.open(fileobj=raw, mode="r|")


class Public(unittest.TestCase):
    def test_what_is_public_may_be_there(self) -> None:
        self.assertEqual(check.file_faults(image(GOOD)), ([], 6))
        for text in ("https://api.viafrei.de/v1", "ghcr.io/mavrovde/viafrei-translator-models@sha256:00", "10.0.0.0/8", "version 1.10.0.0.1",
                     '"GPG_KEY=ABC"', KEY, "http://127.0.0.1:8793", "https://user@example.org/x",
                     "https://api.github.com/users/mavrovde/followers"):
            self.assertEqual(check.text_faults(text.encode()), [], text)

    def test_what_is_not_public_is_a_fault(self) -> None:
        for kind, text in {
            "private key": KEY.replace("P", "RSA P", 1) + "\n" + "A" * 64, "token of GitHub": "ghp_" + "a" * 36, "token of a service": "hf_" + "a" * 34,
            "password": "postgres://me:hunter22@db.example.org/x", "computer": "/Users/somebody/x", "cluster": "http://a.b.svc.cluster.local:1",
            "host": "https://inside.viafrei.de", "repository": "github.com/mavrovde/other", "name": "deployed by viafrei-other",
            "private network": "at 192.168.1.7:80", "sets DB_PASSWORD": '"Env":["DB_PASSWORD=x"]',
        }.items():
            got = check.text_faults(text.encode())
            self.assertTrue(got and kind in " ".join(got), (kind, got))
            self.assertNotIn(text, " ".join(got))
            self.assertTrue(check.file_faults(image(GOOD | {"app/x": text}))[0], kind)

    def test_files_that_keep_credentials_and_missing_papers_are_faults(self) -> None:
        for path in (".env", "app/.env.local", "root/.docker/config.json", "root/.ssh/known_hosts", "app/.git/config", "root/.netrc"):
            found = check.file_faults(image(GOOD | {path: "x", "app/.git": ""}))[0]
            self.assertTrue(any("keeps credentials" in f for f in found), path)
        for path in ("licenses/LICENSE", "licenses/NOTICE"):
            self.assertEqual(check.file_faults(image(GOOD | {path: ""}))[0], [f"no {path}"])
        self.assertEqual(check.file_faults(image({k: v for k, v in GOOD.items() if "base-files" not in k}))[0], ["no copyright text of the Debian package base-files"])
        self.assertEqual(check.file_faults(image(GOOD, link="gone"))[0], ["no copyright text of the Debian package libgcc-s1"])

    def test_the_packages_of_others_may_hold_examples_but_nothing_of_ours(self) -> None:
        for text, fault in (("C:\\Users\\me", False), ("at 192.168.1.7", False), (KEY + "\n" + "A" * 64, False),
                            ("https://inside.viafrei.de", True), ("ghp_" + "a" * 36, True)):
            self.assertEqual(bool(check.file_faults(image(GOOD | {"usr/lib/x.py": text}))[0]), fault, text)
            self.assertTrue(check.file_faults(image(GOOD | {"root/x.py": text}))[0], text)

    def test_weights_are_not_read(self) -> None:
        self.assertEqual(check.file_faults(image(GOOD | {"models/a/model.bin": "at 192.168.1.7"}))[0], [])


if __name__ == "__main__":
    unittest.main()
