"""Enforce the required skill tree and reject ambiguous filesystem identities."""

from pathlib import Path
import tempfile
import unittest

from scripts.maintainability.skills import cli as checker, layout
from scripts.maintainability.skills.tests.fixture import SkillFixture


class SkillLayoutTests(SkillFixture):
    def test_missing_required_skill_is_an_error(self):
        errors = checker.verify(self.root, required_skills=("missing",))
        self.assertEqual(len(errors), 1)
        self.assertIn("required skill is missing", errors[0])

    def test_default_required_skills_include_supervisor_architect(self):
        for name in layout.REQUIRED_SKILLS:
            if name != "supervisor-architect":
                self.write_skill(name)

        errors = checker.verify(self.root)

        self.assertTrue(any(
            "skills/supervisor-architect/SKILL.md" in error and
            "required skill is missing" in error
            for error in errors
        ))

    def test_required_skill_cannot_be_relocated_to_nested_directory(self):
        nested = self.root / "skills" / "extra" / "demo"
        nested.mkdir(parents=True)
        (nested / "SKILL.md").write_text(
            "---\nname: demo\ndescription: A nested skill.\n---\nBody.\n",
            encoding="utf-8",
        )
        errors = self.verify_demo()
        self.assertTrue(any("skills/demo/SKILL.md" in error for error in errors))

    def test_external_symlinked_skill_file_is_rejected(self):
        with tempfile.TemporaryDirectory(prefix="verify-skills-outside-") as outside_dir:
            outside = Path(outside_dir) / "SKILL.md"
            outside.write_text(
                "---\nname: demo\ndescription: External content.\n---\nBody.\n",
                encoding="utf-8",
            )
            directory = self.root / "skills" / "demo"
            directory.mkdir(parents=True)
            (directory / "SKILL.md").symlink_to(outside)
            errors = self.verify_demo()
        self.assertTrue(any("must not be a symlink" in error for error in errors))

    def test_broken_symlinked_required_skill_is_reported(self):
        directory = self.root / "skills" / "demo"
        directory.mkdir(parents=True)
        (directory / "SKILL.md").symlink_to(directory / "missing.md")
        errors = self.verify_demo()
        self.assertTrue(any("must not be a symlink" in error for error in errors))

    def test_symlinked_skill_directory_is_rejected_before_reading(self):
        with tempfile.TemporaryDirectory(prefix="verify-skills-outside-") as outside_dir:
            outside = Path(outside_dir) / "demo"
            outside.mkdir()
            (outside / "SKILL.md").write_text(
                "---\nname: demo\ndescription: External content.\n---\nBody.\n",
                encoding="utf-8",
            )
            (self.root / "skills" / "demo").symlink_to(outside, target_is_directory=True)
            errors = self.verify_demo()
        self.assertTrue(any("symlinked directory" in error for error in errors))

    def test_duplicate_name_and_directory_mismatch_are_rejected(self):
        self.write_skill("demo")
        nested = self.root / "skills" / "extra" / "demo"
        nested.mkdir(parents=True)
        (nested / "SKILL.md").write_text(
            "---\nname: demo\ndescription: Another skill.\n---\nBody.\n",
            encoding="utf-8",
        )
        self.write_skill("other", metadata={"name": "demo", "description": "Another skill."})
        errors = checker.verify(self.root, required_skills=("demo",))
        joined = "\n".join(errors)
        self.assertIn("duplicate skill name 'demo'", joined)
        self.assertIn("must match its skill directory 'other'", joined)


if __name__ == "__main__":
    unittest.main()
