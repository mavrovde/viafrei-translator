"""Unit tests of compare_images.py: no container, no model. scripts/models.test.sh runs them."""

from __future__ import annotations

import os
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import compare_images as c  # noqa: E402

MODELS = {"opus-mt-de-pl": {"src": "de"}, "opus-mt-de-en": {"src": "de"}, "opus-mt-en-ru": {"src": "en"}}
FINE = {c.OLD: {"mib": 500.0, "killed": 0}, c.NEW: {"mib": 600.0, "killed": 0}}


class Fake:
    def __init__(self, name: str, calls: list, change: str = "", lost: str = "", revision: str = "1") -> None:
        self.name, self.calls, self.change, self.lost, self.revision = name, calls, change, lost, revision

    def ask(self, model: str, text: str) -> dict:
        self.calls.append((self.name, model, text))
        if model == self.lost:
            return {"status": 500, "text": None, "model": None, "s": 1.0}
        return {"status": 200, "text": f"{model[-2:]}:{text}" + ("!" if model == self.change else ""), "model": f"{model}@{self.revision}",
                "s": 1.0 if self.name == c.OLD else 0.5}


def found(**new) -> dict:
    return c.compare([Fake(c.OLD, []), Fake(c.NEW, [], **new)], ["a", "b"], MODELS)


class CompareImages(unittest.TestCase):
    def test_both_get_the_same_texts_in_turn_and_the_old_ones_english(self) -> None:
        calls: list = []
        got = c.compare([Fake(c.OLD, calls), Fake(c.NEW, calls, change="opus-mt-de-en")], ["a", "b"], MODELS)
        self.assertEqual([x[0] for x in calls[2:6]], [c.OLD, c.NEW, c.NEW, c.OLD])
        self.assertEqual(got["opus-mt-en-ru"]["asked"], ["en:a", "en:b"])

    def test_the_same_is_no_fault(self) -> None:
        self.assertEqual(c.wrong(found(), FINE), [])
        text = c.report(found(), FINE, [], "x")
        self.assertIn("6 of 6 translations are the same, 0 differ.", text)
        self.assertIn("| opus-mt-de-pl | 2 | 2 | 1.000 | 0.500 | 0.50 |", text)
        self.assertTrue(text.endswith("None."))

    def test_a_translation_that_differs_is_listed_and_no_fault(self) -> None:
        got = found(change="opus-mt-de-pl")
        self.assertEqual(c.wrong(got, FINE), [])
        text = c.report(got, FINE, [], "x")
        self.assertIn("4 of 6 translations are the same, 2 differ.", text)
        self.assertIn("- opus-mt-de-pl: `a`\n  - old: `pl:a`\n  - new: `pl:a!`", text)

    def test_a_text_without_an_answer_is_a_fault(self) -> None:
        self.assertEqual(c.wrong(found(lost="opus-mt-de-pl"), FINE)[0], "opus-mt-de-pl: the new image left 2 of 2 texts without an answer")

    def test_another_revision_is_a_fault(self) -> None:
        self.assertEqual(len(c.wrong(found(revision="2"), FINE)), len(MODELS))

    def test_the_memory_is_held_to_the_limit(self) -> None:
        for bad in ({"mib": 1024.0, "killed": 0}, {"mib": 100.0, "killed": 1}):
            self.assertEqual(len(c.wrong(found(), {**FINE, c.NEW: bad})), 1)
            self.assertEqual(c.wrong(found(), {**FINE, c.OLD: bad}), [])


if __name__ == "__main__":
    unittest.main()
