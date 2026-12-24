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


def tar_of(files: dict, links: dict | None = None, mode: str = "w") -> bytes:
    raw = io.BytesIO()
    with tarfile.open(fileobj=raw, mode=mode) as tar:
        for name, content in files.items():
            content = content if isinstance(content, bytes) else content.encode()
            info = tarfile.TarInfo(name)
            info.size = len(content)
            tar.addfile(info, io.BytesIO(content))
        for name, to in (links or {}).items():
            info = tarfile.TarInfo(name)
            info.type, info.linkname = tarfile.SYMTYPE, to
            tar.addfile(info)
    return raw.getvalue()


def stream(raw: bytes) -> tarfile.TarFile:
    return tarfile.open(fileobj=io.BytesIO(raw), mode="r|")


def image(files: dict, link: str = "gcc-12-base", later: dict | None = None, beside: dict | None = None) -> tarfile.TarFile:
    """An archive as docker save writes it: a layer, a second one, packed, and JSON beside them."""
    layers = [tar_of(files, {"usr/share/doc/libgcc-s1": link}), tar_of(later or {"tmp/x": "x"}, mode="w:gz")]
    return stream(tar_of({"blobs/sha256/a": layers[0], "blobs/sha256/b": layers[1], "blobs/sha256/c": '{"config":{}}', "index.json": "{}", **(beside or {})}))


class Public(unittest.TestCase):
    def test_what_is_public_may_be_there(self) -> None:
        self.assertEqual(check.layer_faults(image(GOOD)), ([], 7))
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
            self.assertTrue(check.layer_faults(image(GOOD | {"app/x": text}))[0], kind)

    def test_files_that_keep_credentials_and_missing_papers_are_faults(self) -> None:
        for path in (".env", "app/.env.local", "root/.docker/config.json", "root/.ssh/known_hosts", "app/.git/config", "root/.netrc"):
            found = check.layer_faults(image(GOOD | {path: "x", "app/.git": ""}))[0]
            self.assertTrue(any("keeps credentials" in f for f in found), path)
        for path in ("licenses/LICENSE", "licenses/NOTICE"):
            self.assertEqual(check.layer_faults(image(GOOD | {path: ""}))[0], [f"no {path}"])
        self.assertEqual(check.layer_faults(image({k: v for k, v in GOOD.items() if "base-files" not in k}))[0], ["no copyright text of the Debian package base-files"])
        self.assertEqual(check.layer_faults(image(GOOD, link="gone"))[0], ["no copyright text of the Debian package libgcc-s1"])

    def test_the_packages_of_others_may_hold_examples_but_nothing_of_ours(self) -> None:
        for text, fault in (("C:\\Users\\me", False), ("at 192.168.1.7", False), (KEY + "\n" + "A" * 64, False),
                            ("https://inside.viafrei.de", True), ("ghp_" + "a" * 36, True)):
            self.assertEqual(bool(check.layer_faults(image(GOOD | {"usr/lib/x.py": text}))[0]), fault, text)
            self.assertTrue(check.layer_faults(image(GOOD | {"root/x.py": text}))[0], text)

    def test_a_file_that_a_later_layer_deletes_is_found(self) -> None:
        for later in ({"app/.wh.x": ""}, {"app/.wh..wh..opq": ""}, {"app/x": "clean"}):
            found = check.layer_faults(image(GOOD | {"app/x": "ghp_" + "a" * 36}, later=later))[0]
            self.assertEqual(found, ["layer obs/sha256/a: app/x: holds a token of GitHub"], later)
        # In the second, packed layer too.
        self.assertEqual(len(check.layer_faults(image(GOOD, later={"root/.netrc": "x"}))[0]), 1)

    def test_what_lies_beside_the_layers_is_read_and_nothing_is_passed_over(self) -> None:
        for name, content, said in (("p", '{"a":"https://inside.viafrei.de"}', "a host"), ("z", b"\x28\xb5\x2f\xfd" + b"\0" * 2000, "nobody has looked"),
                                    ("t", "ghp_" + "a" * 36, "nobody has looked")):
            found = check.layer_faults(image(GOOD, beside={f"blobs/sha256/{name}": content}))[0]
            self.assertTrue(len(found) == 1 and said in found[0], (name, found))
        self.assertEqual(check.layer_faults(image(GOOD, beside={"blobs/sha256/empty": b"\0" * 1024, "oci-layout": '{"imageLayoutVersion":"1.0.0"}'}))[0], [])

    def test_a_deleted_licence_text_is_a_fault(self) -> None:
        for path in ("licenses/.wh.NOTICE", "usr/share/doc/base-files/.wh.copyright", "usr/share/doc/.wh..wh..opq", ".wh.licenses", "usr/share/.wh.doc"):
            self.assertEqual(check.layer_faults(image(GOOD, later={path: ""}))[0], [f"{path}: a layer deletes licence texts"])

    def test_the_example_in_pips_urllib3_is_no_password(self) -> None:
        for address, faults in (("http://username:password@host.com:80/path", 0), ("http://username:passw0rd@host.com:80/path", 1)):
            self.assertEqual(len(check.layer_faults(image(GOOD | {"usr/lib/url.py": address}))[0]), faults, address)

    def test_weights_are_not_read(self) -> None:
        self.assertEqual(check.layer_faults(image(GOOD | {"models/a/model.bin": "at 192.168.1.7"}))[0], [])


if __name__ == "__main__":
    unittest.main()
