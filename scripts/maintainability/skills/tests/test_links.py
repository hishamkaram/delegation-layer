"""Validate the exact local and authoritative link destinations."""

from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from scripts.maintainability.skills import cli as checker, links as authority
from scripts.maintainability.skills.tests.fixture import SkillFixture


class SkillLinksTests(SkillFixture):
    def test_authority_links_are_required_for_go_reviewer(self):
        self.write_authority_targets()
        self.write_skill(name="go-reviewer", body="A review skill.\n")
        errors = checker.verify(self.root, required_skills=("go-reviewer",))
        self.assertTrue(any("required authoritative link" in error for error in errors))

    def test_authority_links_pass_when_all_required_destinations_are_linked(self):
        required = self.write_authority_targets()
        links = "\n".join(
            f"Read [contract]({Path('..') / '..' / relative})."
            for relative in required
        )
        self.write_skill(name="go-reviewer", body=links + "\n")
        self.assertEqual(checker.verify(self.root, required_skills=("go-reviewer",)), [])

    def test_required_authorities_are_the_relevant_exact_sections(self):
        self.assertEqual(authority.REQUIRED_AUTHORITY_LINKS, {
            "add-an-adapter": (
                "agents/_data/adapter-contract.md#2-launch-planning-and-preflight-policy",
                "agents/_data/adapter-contract.md#4-evidence-capture-and-publication-predicates",
            ),
            "go-reviewer": (
                "agents/_data/maintainability-contract.md#review-dimensions",
                "agents/_data/code-quality-floor.md#3-testing-and-verification-discipline",
            ),
            "live-e2e": (
                "agents/_data/maintainability-contract.md#provider-checks",
                "agents/_data/delegation-invariants.md#3-supervision-deadlines-and-forbidden-signals",
            ),
            "supervisor-architect": (
                "agents/_data/maintainability-contract.md#recovery-and-verification",
                "agents/_data/delegation-invariants.md#4-supervisor-admission-ordering",
            ),
        })

    def test_authority_whole_file_links_do_not_satisfy_required_sections(self):
        required = self.write_authority_targets()
        links = "\n".join(
            f"[contract](../../{relative.split('#', 1)[0]})" for relative in required
        )
        self.write_skill(name="go-reviewer", body=links)
        errors = checker.verify(self.root, required_skills=("go-reviewer",))
        self.assertTrue(any("required authoritative link" in error for error in errors))

    def test_authority_wrong_sections_do_not_satisfy_required_sections(self):
        required = self.write_authority_targets()
        links = "\n".join(
            f"[contract](../../{relative.split('#', 1)[0]}#wrong-section)"
            for relative in required
        )
        self.write_skill(name="go-reviewer", body=links)
        errors = checker.verify(self.root, required_skills=("go-reviewer",))
        self.assertTrue(any("required authoritative link" in error for error in errors))

    def test_authority_sections_accept_canonical_paths_and_angle_links(self):
        required = self.write_authority_targets()
        links = "\n".join(
            f"[contract](<../../{relative.replace('_data/', '_data/../_data/')}>)"
            for relative in required
        )
        self.write_skill(name="go-reviewer", body=links)
        self.assertEqual(checker.verify(self.root, required_skills=("go-reviewer",)), [])

    def test_two_authority_sections_in_one_file_are_required_separately(self):
        name = "add-an-adapter"
        required = self.write_authority_targets(name)
        for index, missing in enumerate(required):
            with self.subTest(missing=missing):
                links = "\n".join(
                    f"[contract](../../{relative})"
                    for other_index, relative in enumerate(required) if other_index != index
                )
                self.write_skill(name=name, body=links)
                errors = checker.verify(self.root, required_skills=(name,))
                self.assertEqual(errors, [
                    f"{self.root / 'skills' / name / 'SKILL.md'}: "
                    f"required authoritative link to {missing!r} is missing",
                ])

    def test_fixture_resolves_owned_temp_alias_for_exact_authority_diagnostics(self):
        with tempfile.TemporaryDirectory(prefix="verify-skills-alias-") as directory:
            parent = Path(directory).resolve()
            target = parent / "target"
            target.mkdir()
            alias = parent / "alias"
            alias.symlink_to(target, target_is_directory=True)
            temporary = tempfile.TemporaryDirectory(prefix="repository-", dir=alias)
            with temporary:
                fixture = SkillFixture()
                with patch.object(tempfile, "TemporaryDirectory", return_value=temporary):
                    fixture.setUp()
                raw_root = Path(temporary.name)
                canonical_root = raw_root.resolve()
                self.assertNotEqual(raw_root, canonical_root)
                self.assertEqual(fixture.root, canonical_root)
                name = "add-an-adapter"
                required = fixture.write_authority_targets(name)
                fixture.write_skill(name=name, body=f"[contract](../../{required[0]})")
                expected = [
                    f"{canonical_root / 'skills' / name / 'SKILL.md'}: "
                    f"required authoritative link to {required[1]!r} is missing",
                ]
                self.assertEqual(checker.verify(raw_root, required_skills=(name,)), expected)

    def test_authority_sections_cannot_be_satisfied_by_external_paths(self):
        required = self.write_authority_targets()
        with tempfile.TemporaryDirectory(prefix="verify-skills-outside-") as outside:
            relative_path, _, fragment = required[0].partition("#")
            target = Path(outside) / relative_path
            target.parent.mkdir(parents=True)
            target.write_text("# Contract\n", encoding="utf-8")
            for destination in (
                f"https://example.invalid/{required[0]}",
                f"//example.invalid/{required[0]}",
                f"../../../{Path(outside).name}/{relative_path}#{fragment}",
            ):
                with self.subTest(destination=destination):
                    links = [f"[external]({destination})"]
                    links.extend(f"[contract](../../{relative})" for relative in required[1:])
                    self.write_skill(name="go-reviewer", body="\n".join(links))
                    errors = checker.verify(self.root, required_skills=("go-reviewer",))
                    self.assertTrue(any(
                        "required authoritative link" in error and repr(required[0]) in error
                        for error in errors
                    ))

    def test_broken_relative_link_reports_file_and_line(self):
        self.write_skill(body="See [the missing contract](../../agents/nope.md).\n")
        errors = self.verify_demo()
        self.assertEqual(len(errors), 1)
        self.assertIn("SKILL.md:5", errors[0])
        self.assertIn("does not exist", errors[0])

    def test_empty_relative_link_reports_diagnostic(self):
        self.write_skill(body="See [the missing contract]().\n")
        errors = self.verify_demo()
        self.assertEqual(len(errors), 1)
        self.assertIn("empty destination", errors[0])

    def test_reference_links_and_definitions_are_rejected_explicitly(self):
        self.write_skill(body="See [the contract][contract].\n\n[contract]: ../../guide.md\n")
        errors = self.verify_demo()
        joined = "\n".join(errors)
        self.assertIn("reference-style Markdown links are unsupported", joined)
        self.assertIn("reference-style Markdown link definitions are unsupported", joined)

    def test_balanced_parenthesized_and_angle_destinations_pass(self):
        docs = self.root / "docs"
        docs.mkdir()
        (docs / "foo_(bar).md").write_text("# Guide\n", encoding="utf-8")
        (docs / "foo bar.md").write_text("# Guide\n", encoding="utf-8")
        self.write_skill(
            body=(
                "Read [the balanced guide](../../docs/foo_(bar).md).\n"
                "Read [the spaced guide](<../../docs/foo bar.md>).\n"
            )
        )
        self.assertEqual(self.verify_demo(), [])

    def test_absolute_and_windows_link_paths_are_rejected_before_scheme_skip(self):
        for target in ("/tmp/outside.md", "C:/outside.md", r"C:\\outside.md"):
            with self.subTest(target=target):
                self.write_skill(body=f"Read [outside]({target}).\n")
                errors = self.verify_demo()
                self.assertEqual(len(errors), 1)
                self.assertIn("must be relative", errors[0])

    def test_protocol_relative_external_url_is_not_a_local_path(self):
        self.write_skill(body="[external](//example.com/docs)\n")
        self.assertEqual(self.verify_demo(), [])

    def test_empty_angle_destination_and_titles_are_rejected(self):
        for destination in ('<>', '<> "title"', '<../../guide.md> "title"',
                            '../../guide.md "title"'):
            with self.subTest(destination=destination):
                (self.root / "guide.md").write_text("Guide\n")
                self.write_skill(body="[guide](" + destination + ")\n")
                self.assertTrue(self.verify_demo())

    def test_angle_destination_parentheses_are_literal(self):
        (self.root / "guide)name.md").write_text("Guide\n")
        self.write_skill(body="[guide](<../../guide)name.md>)\n")
        self.assertEqual(self.verify_demo(), [])


if __name__ == "__main__":
    unittest.main()
