"""Validate metadata, scalar decoding and unfinished markers in skill documents."""

import unittest

from scripts.maintainability.skills.tests.fixture import SkillFixture


class SkillDocumentTests(SkillFixture):
    def test_malformed_metadata_reports_duplicate_and_blank_fields(self):
        directory = self.root / "skills" / "demo"
        directory.mkdir(parents=True)
        (directory / "SKILL.md").write_text(
            "---\nname: demo\nname: demo\ndescription: []\n---\nBody.\n",
            encoding="utf-8",
        )
        errors = self.verify_demo()
        joined = "\n".join(errors)
        self.assertIn("SKILL.md", joined)
        self.assertIn("duplicate metadata field 'name'", joined)
        self.assertIn("must begin with an ASCII letter", joined)

    def test_missing_metadata_field_is_an_error(self):
        self.write_skill(metadata={"name": "demo"})
        errors = self.verify_demo()
        self.assertTrue(any("missing 'description'" in error for error in errors))

    def test_blank_metadata_field_is_an_error(self):
        self.write_skill(metadata={"name": "demo", "description": ""})
        errors = self.verify_demo()
        self.assertTrue(any("description' must be non-blank" in error for error in errors))

    def test_quoted_description_allows_yaml_punctuation(self):
        self.write_skill(metadata={"name": "demo", "description": '"A description: with punctuation."'})
        self.assertEqual(self.verify_demo(), [])

    def test_unquoted_yaml_special_scalars_are_rejected(self):
        for value in ("[]", "yes", "2026-09-14", "0x10"):
            with self.subTest(value=value):
                self.write_skill(metadata={"name": "demo", "description": value})
                errors = self.verify_demo()
                self.assertTrue(any("metadata field 'description'" in error for error in errors))

    def test_explicit_scaffold_marker_fails_without_flagging_lowercase_words(self):
        self.write_skill(body="Keep a todo list, but remove TODO: finish this section.\n")
        errors = self.verify_demo()
        self.assertEqual(len(errors), 1)
        self.assertIn("unfinished scaffold marker 'TODO'", errors[0])


if __name__ == "__main__":
    unittest.main()
