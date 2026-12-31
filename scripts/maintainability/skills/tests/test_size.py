"""A published skill file must stay readable for the install check."""

import unittest

from scripts.maintainability.skills import cli as checker
from scripts.maintainability.skills.tests.fixture import SkillFixture


class PublishedSkillSizeTests(SkillFixture):
    def errors_for(self, skill, size):
        self.write_skill(skill)
        reference = self.root / "skills" / skill / "references" / "long.md"
        reference.parent.mkdir()
        reference.write_bytes(b"a" * size)
        return checker.verify(self.root, required_skills=(skill,))

    def test_the_largest_readable_file_is_accepted(self):
        self.assertEqual(self.errors_for("agent-integration", 65536), [])

    def test_one_byte_more_is_refused(self):
        errors = self.errors_for("agent-integration", 65537)
        self.assertEqual(len(errors), 1)
        self.assertIn("references/long.md: 65537 bytes", errors[0])

    def test_a_repository_only_skill_has_no_such_limit(self):
        self.assertEqual(self.errors_for("go-reviewer-notes", 65537), [])


if __name__ == "__main__":
    unittest.main()
