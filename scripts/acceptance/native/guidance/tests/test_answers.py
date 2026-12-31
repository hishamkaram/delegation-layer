"""A published result gives every answer with its origin, or is refused."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native.guidance.answers import sections

TWO_ANSWERS = (b"[delegate responses v1]\n"
               b"[delegate response result_index=0 origin=caller bytes=5]\nfirst\n"
               b"[delegate response result_index=2 origin=guidance bytes=6]\nsecond\n")


class SectionTests(unittest.TestCase):
    def test_every_answer_is_read_with_its_origin(self):
        self.assertEqual(sections(TWO_ANSWERS), [(0, "caller", b"first"), (2, "guidance", b"second")])
        self.assertEqual(sections(b"only"), [(0, "caller", b"only")])
        for name, payload in (("short body", TWO_ANSWERS[:-3]), ("wrong size", TWO_ANSWERS.replace(b"=6", b"=5")),
                              ("trailing text", TWO_ANSWERS + b"more")):
            with self.subTest(name), self.assertRaises(AcceptanceFailure):
                sections(payload)


if __name__ == "__main__":
    unittest.main()
