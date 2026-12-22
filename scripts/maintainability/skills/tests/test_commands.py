"""Accept documented make commands only when the referenced rule exists or is planned."""

import unittest

from scripts.maintainability.skills.tests.fixture import SkillFixture


class SkillCommandsTests(SkillFixture):
    def test_stale_make_target_is_rejected(self):
        self.write_skill(body="Run `make missing-target`.\n")
        errors = self.verify_demo()
        self.assertEqual(len(errors), 1)
        self.assertIn("make target 'missing-target'", errors[0])
        self.assertIn("Makefile", errors[0])

    def test_unsupported_make_options_extra_targets_and_assignments_are_rejected(self):
        bodies = (
            "Run `make check missing-target`.\n",
            "Run `make -j missing-target`.\n",
            "Run `make missing-target --no-print-directory`.\n",
            "Run `make missing-target VAR=1`.\n",
            "Run `make`.\n",
        )
        for body in bodies:
            with self.subTest(body=body):
                self.write_skill(body=body)
                errors = self.verify_demo()
                self.assertTrue(any("unsupported make command shape" in error for error in errors))

    def test_command_shaped_one_target_without_inline_code_is_checked(self):
        self.write_skill(body="make check\n")
        self.assertEqual(self.verify_demo(), [])

    def test_planned_marker_cannot_bypass_another_command_on_the_line(self):
        self.write_skill(body="Run `make future-target` [planned] and `make missing-target`.\n")
        errors = self.verify_demo()
        joined = "\n".join(errors)
        self.assertIn("planned marker is ambiguous", joined)
        self.assertIn("make target 'future-target'", joined)
        self.assertIn("make target 'missing-target'", joined)

    def test_shared_rule_declares_every_target_but_no_prerequisites_or_recipe_words(self):
        self.root.joinpath("Makefile").write_text(
            "check-platform check-platform-macos-base: prerequisite\n\t@true\n"
            "test-race test-race-macos-base test-race-macos-app:\n\techo other:\n",
            encoding="utf-8",
        )
        self.write_skill(body="Run `make check-platform` or `make check-platform-macos-base`.\n"
                         "Run `make test-race`, `make test-race-macos-base` or `make test-race-macos-app`.\n")
        self.assertEqual(self.verify_demo(), [])
        self.write_skill(body="Run `make prerequisite` or `make other`.\n")
        errors = self.verify_demo()
        self.assertEqual(len(errors), 2)
        for target in ("prerequisite", "other"):
            self.assertTrue(any(f"make target '{target}'" in error for error in errors))

    def test_phony_declaration_without_rule_is_not_a_target(self):
        self.root.joinpath("Makefile").write_text(
            ".PHONY: declared-only\ncheck:\n\t@true\n", encoding="utf-8"
        )
        self.write_skill(body="Run `make declared-only`.\n")
        errors = self.verify_demo()
        self.assertEqual(len(errors), 1)
        self.assertIn("declared-only", errors[0])

    def test_planned_make_target_is_allowed_with_explicit_marker(self):
        self.write_skill(body="Run `make future-target` [planned] after implementation.\n")
        self.assertEqual(self.verify_demo(), [])

    def test_planned_markers_in_command_lines_and_fences(self):
        for body in ("make future [planned]\n", "```sh\nmake future (planned)\n```\n",
                     "Run `make future [planned]`.\n"):
            with self.subTest(body=body):
                self.write_skill(body=body)
                self.assertEqual(self.verify_demo(), [])

    def test_target_names_without_a_make_invocation_are_not_commands(self):
        self.write_skill(body="The `make-lint` and `make.foo` targets are names.\n")
        self.assertEqual(self.verify_demo(), [])

    def test_make_named_targets_are_not_additional_commands(self):
        for target in ("make", "make-lint", "make.foo", "remake"):
            with self.subTest(target=target):
                (self.root / "Makefile").write_text(target + ":\n\t@true\n")
                self.write_skill(body="Run `make " + target + "`.\n")
                self.assertEqual(self.verify_demo(), [])


if __name__ == "__main__":
    unittest.main()
