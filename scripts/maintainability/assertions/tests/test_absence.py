"""Random temporary names must not decide whether an absence assertion passes."""

from pathlib import Path
import unittest

from scripts.maintainability.assertions.absence import FragileAbsence, fragile_absences


SCRIPTS = Path(__file__).resolve().parents[3]


class FragileAbsenceTests(unittest.TestCase):
    def test_short_word_searched_in_serialized_text_is_refused(self):
        for text in ("json.dumps(value)", "str(error)", "repr(error)", "path.read_text()", "path.read_bytes()",
                     "data.decode()", "stream.getvalue()", "path.read_text().lower()"):
            with self.subTest(text=text):
                self.assertEqual(fragile_absences(f"\nself.assertNotIn('raw', {text})\n"), (FragileAbsence(2, "raw"),))
        self.assertEqual(fragile_absences("self.assertNotIn(b'auth', path.read_bytes())"), (FragileAbsence(1, "auth"),))

    def test_assertions_a_random_name_cannot_break_are_accepted(self):
        for assertion in (
                "self.assertNotIn('raw', value)",
                "self.assertNotIn('raw', value['recheck'])",
                "self.assertNotIn('raw', json.dumps(value).replace(str(root), ''))",
                "self.assertNotIn('RAW', path.read_text())",
                "self.assertNotIn('\"raw\"', json.dumps(value))",
                "self.assertNotIn('raw-content', json.dumps(value))",
                "self.assertNotIn('canary', json.dumps(value))",
                "self.assertIn('raw', json.dumps(value))",
        ):
            with self.subTest(assertion=assertion):
                self.assertEqual(fragile_absences(assertion), ())

    def test_maintained_python_tests_have_no_fragile_absence(self):
        sources = sorted(SCRIPTS.rglob("test_*.py"))
        self.assertIn(Path(__file__).resolve(), sources)
        found = [f"{path.relative_to(SCRIPTS.parent)}:{absence.line}: {absence.word!r}"
                 for path in sources for absence in fragile_absences(path.read_text(encoding="utf-8"))]
        self.assertEqual(found, [], "a random temporary name can contain these words; "
                                    "compare the parsed fields, or remove the random path from the text first")


if __name__ == "__main__":
    unittest.main()
