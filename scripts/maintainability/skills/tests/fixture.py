"""Stage isolated skill trees and their declared authority files."""

from pathlib import Path
import tempfile
import unittest

from scripts.maintainability.skills import cli as checker, links as authority


class SkillFixture(unittest.TestCase):
    """Temporary repository root with a Makefile, plus skill-writing helpers."""

    def setUp(self):
        self.tempdir = tempfile.TemporaryDirectory(prefix="verify-skills-")
        self.root = Path(self.tempdir.name).resolve()
        (self.root / "skills").mkdir()
        (self.root / "Makefile").write_text("check:\n\t@true\n", encoding="utf-8")

    def tearDown(self):
        self.tempdir.cleanup()

    def write_skill(self, name="demo", body="A small skill.\n", metadata=None):
        directory = self.root / "skills" / name
        directory.mkdir(parents=True, exist_ok=True)
        fields = metadata or {
            "name": name,
            "description": "A useful skill description.",
        }
        frontmatter = "---\n" + "".join(f"{key}: {value}\n" for key, value in fields.items()) + "---\n"
        (directory / "SKILL.md").write_text(frontmatter + body, encoding="utf-8")

    def verify_demo(self):
        return checker.verify(self.root, required_skills=("demo",))

    def write_authority_targets(self, name="go-reviewer"):
        required = authority.REQUIRED_AUTHORITY_LINKS[name]
        for relative in required:
            target = self.root / relative.split("#", 1)[0]
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text("# Contract\n", encoding="utf-8")
        return required
