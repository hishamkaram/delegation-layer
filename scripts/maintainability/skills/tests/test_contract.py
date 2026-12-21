"""Exercise the complete skill verifier and command-line diagnostics."""

from contextlib import redirect_stderr
from io import StringIO
from pathlib import Path
import unittest

from scripts.maintainability.skills import cli as checker
from scripts.maintainability.skills.tests.fixture import SkillFixture


class VerifySkillsTests(SkillFixture):
    def test_current_repository_has_valid_skills(self):
        errors = checker.verify(Path(__file__).resolve().parents[4])
        self.assertEqual(errors, [])

    def test_valid_links_commands_and_ordinary_prose_pass(self):
        (self.root / "guide.md").write_text("# Guide\n", encoding="utf-8")
        self.write_skill(
            body=(
                "Please make a plan before editing; that is ordinary prose.\n"
                "Read [the guide](../../guide.md#start).\n"
                "Run `make check`.\n"
                "External [reference](https://example.com/docs).\n"
                "Keep a todo list for follow-up notes.\n"
            )
        )
        self.assertEqual(self.verify_demo(), [])

    def test_cli_returns_nonzero_and_actionable_diagnostic(self):
        self.write_skill(body="Run `make stale`.\n")
        output = StringIO()
        with redirect_stderr(output):
            status = checker.main([str(self.root)])
        self.assertEqual(status, 1)
        self.assertIn("verify-skills:", output.getvalue())
        self.assertIn("stale", output.getvalue())


if __name__ == "__main__":
    unittest.main()
