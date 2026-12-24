"""Unit tests of licences.py — stdlib only (scripts/models.test.sh runs them)."""

from __future__ import annotations

import json
import os
import sys
import tempfile
import unittest
from importlib import metadata
from types import SimpleNamespace

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import licences  # noqa: E402


def package(root: str, name: str, texts: list[str]) -> metadata.Distribution:
    info = os.path.join(root, f"{name}-1.dist-info")
    os.makedirs(info)
    files = [t if "/_vendor/" in t else f"{name}-1.dist-info/{t}" for t in texts] + [f"{name}/license_check.py"]
    for t, f in zip(texts, files):
        os.makedirs(os.path.dirname(os.path.join(root, f)), exist_ok=True)
        with open(os.path.join(root, f), "w", encoding="utf-8") as fh:
            fh.write(f"{name}: {t}")
    with open(os.path.join(info, "METADATA"), "w", encoding="utf-8") as fh:
        fh.write(f"Metadata-Version: 2.1\nName: {name}\nVersion: 1\n")
    with open(os.path.join(info, "RECORD"), "w", encoding="utf-8") as fh:
        fh.write("".join(f"{f},,\n" for f in files))
    return metadata.Distribution.at(info)


class Licences(unittest.TestCase):
    def test_each_package_gets_its_texts_and_one_without_is_named(self) -> None:
        with tempfile.TemporaryDirectory() as root:
            texts, out = os.path.join(root, "texts"), os.path.join(root, "out")
            os.makedirs(texts)
            with open(os.path.join(texts, "Apache-2.0.txt"), "w", encoding="utf-8") as fh:
                fh.write("Apache")
            wheel = package(root, "ctranslate2", ["licenses/CTranslate2/LICENSE", "licenses/MKL/LICENSE", "licenses/libgomp/COPYING.RUNTIME", "licenses/libgomp/NOTICE"])
            missing = licences.collect(
                [package(root, "Alpha", ["LICENSE.txt", "licenses/NOTICE", "Alpha/_vendor/in-1.dist-info/LICENSE.txt"]), wheel,
                 package(root, "sentencepiece", []), package(root, "beta", ["NOTICE"]),
                 package(root, "gamma", ["gamma/_vendor/in-1.dist-info/LICENSE"])], texts, out)
            self.assertEqual([m for m in missing if " " not in m], ["beta", "gamma"])
            self.assertIn("sentencepiece (sentencepiece/esaxx.txt)", missing)
            with open(os.path.join(out, "alpha", "Alpha-1.dist-info", "LICENSE.txt"), encoding="utf-8") as fh:
                self.assertEqual(fh.read(), "Alpha: LICENSE.txt")
            self.assertTrue(os.path.isfile(os.path.join(out, "alpha", "Alpha-1.dist-info", "licenses", "NOTICE")))
            self.assertTrue(os.path.isfile(os.path.join(out, "alpha", "Alpha", "_vendor", "in-1.dist-info", "LICENSE.txt")))
            with open(os.path.join(out, "sentencepiece", "sentencepiece.dist-info", "LICENSE"), encoding="utf-8") as fh:
                self.assertEqual(fh.read(), "Apache")
            for text in ("CTranslate2/LICENSE", "MKL/LICENSE", "libgomp/COPYING.RUNTIME", "libgomp/NOTICE"):
                self.assertTrue(os.path.isfile(os.path.join(out, "ctranslate2", "ctranslate2-1.dist-info", "licenses", text)), text)
            self.assertFalse(os.path.exists(os.path.join(out, "beta")))

    def test_the_published_ctranslate2_has_no_text_and_stops_the_build(self) -> None:
        with tempfile.TemporaryDirectory() as root:
            self.assertEqual(licences.collect([package(root, "ctranslate2", [])], root, os.path.join(root, "out")), ["ctranslate2"])

    def test_a_text_outside_the_directory_is_refused(self) -> None:
        with tempfile.TemporaryDirectory() as root:
            out = os.path.join(root, "a", "b", "out")
            text = os.path.join(root, "text")
            with open(text, "w", encoding="utf-8") as fh:
                fh.write("text")
            # A package that only claims such a file: the test itself writes nothing outside.
            bad = SimpleNamespace(metadata={"Name": "delta"}, files=["delta-1.dist-info/LICENSE", "../x-1.dist-info/LICENSE"], locate_file=lambda _f: text)
            with self.assertRaisesRegex(ValueError, "outside its directory"):
                licences.collect([bad], root, out)
            self.assertFalse(os.path.exists(os.path.join(out, "x-1.dist-info")))

    def test_a_library_with_the_cuda_runtime_is_no_release(self) -> None:
        with tempfile.TemporaryDirectory() as root:
            library = "../ctranslate2.libs/libctranslate2-1.so"
            clean = [package(root, "ctranslate2", [library])]
            self.assertIsNone(licences.cuda_runtime(clean))
            path = os.path.join(root, "ctranslate2.libs", "libctranslate2-1.so")
            for mark in (b"libcudart_static_00", b"cudart_context.cpp"):
                with open(path, "wb") as fh:
                    fh.write(b"\0ELF" + mark + b"\0")
                self.assertIn("CUDA runtime", str(licences.cuda_runtime(clean)))
            self.assertIn("no library", str(licences.cuda_runtime([package(root, "other", [])])))

    def test_the_notice_credits_every_model_as_both_licences_ask(self) -> None:
        root = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..")
        if not os.path.isfile(os.path.join(root, "NOTICE")):
            self.skipTest("the image's build has no checkout")
        with open(os.path.join(root, "NOTICE"), encoding="utf-8") as fh:
            notice = fh.read()
        with open(os.path.join(root, "models", "models.json"), encoding="utf-8") as fh:
            models = json.load(fh)["models"]
        apache, cc = notice.index("\nApache License 2.0, and CC BY 4.0 in the author's packages:\n"), notice.index("\nCC BY 4.0:\n")
        for name, m in models.items():
            at = notice.find(f"  {name}\n    https://huggingface.co/{m['repo']}/tree/{m['revision']}\n")
            self.assertTrue(apache < at < cc if m["hub_license_tag"] == "apache-2.0" else m["hub_license_tag"] == "cc-by-4.0" and at > cc, name)
        for owed in (f"carries {len(models)} OPUS-MT models", "University of Helsinki", "CHANGED: ViaFrei converted every model", "without any warranty",
                     "The image contains no training data.",
                     "https://creativecommons.org/licenses/by/4.0/"):
            self.assertIn(owed, notice)
        for text in ("Apache-2.0.txt", "CC-BY-4.0.txt", "libyaml.txt", "python-incorporated.rst"):
            self.assertIn(text, notice)
            self.assertTrue(os.path.getsize(os.path.join(root, "THIRD_PARTY_LICENSES", text)) > 1000, text)

    def test_the_texts_the_repository_must_bring_are_there(self) -> None:
        here = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "THIRD_PARTY_LICENSES")
        if not os.path.isdir(here):
            self.skipTest("the image's build has no checkout")
        for names in licences.WITHOUT.values():
            for name in names:
                self.assertTrue(os.path.getsize(os.path.join(here, name)) > 1000, name)


if __name__ == "__main__":
    unittest.main()
