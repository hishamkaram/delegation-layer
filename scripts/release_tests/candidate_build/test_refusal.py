"""Admission failure, retry isolation and setup failures."""

import contextlib
import io
import json
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_tests.candidate_build import fixtures as support
from scripts.release_tests import source_fixtures as source_checkout
from scripts.release_tests.candidate_build.fixtures import FixtureCase
from scripts.release_tests.release_fixture import FixtureTree
from scripts.acceptance.testing.resources import open_descriptors
from scripts.acceptance.processes.control import run as operations
from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.acceptance.evidence.source import VerificationError


class RefusalTests(FixtureCase):
    def assert_refused(self, result, code, *, stage=None):
        self.assertEqual(result.exit_code, 1, result.output)
        self.assertIn(code, result.output)
        if stage:
            self.assertIn(stage, result.output)
        self.assertFalse((self.scratch / "payload").exists())
        self.assertFalse((self.scratch / "work").exists())
        receipt = self.receipt()
        self.assertEqual((receipt["verdict"], receipt["failure"]["code"]), ("fail", code))

    def test_dirty_or_untracked_source_is_refused(self):
        repository = self.fixture.repository
        for change in (lambda: (repository / "go.sum").write_text("changed\n"),
                       lambda: (repository / "stray.txt").write_text("x\n")):
            with self.subTest(change=change):
                self.fixture.require_resolved("fixture source change")
                change()
                self.assert_refused(self.build(), "source_not_clean")
                self.fixture.restore()
                (self.scratch / "receipt.json").unlink()

    def test_head_base_version_and_root_must_match_the_request(self):
        self.assert_refused(self.build(commit=self.fixture.base), "source_head_mismatch")
        (self.scratch / "receipt.json").unlink()
        self.assert_refused(self.build(**{"base-commit": "1" * 40}), "command_failed", stage="git-base-commit")
        (self.scratch / "receipt.json").unlink()
        self.assert_refused(self.build(version="0.1.38"), "package_version_mismatch")

    def test_base_that_is_not_an_ancestor_is_refused(self):
        unrelated = source_checkout.git(self.fixture.repository, "commit-tree", self.fixture.tree, "-m", "unrelated",
                                tree=self.fixture.fixture_tree)
        self.assert_refused(self.build(**{"base-commit": unrelated}), "command_failed",
                            stage="git-base-ancestor")

    def test_malformed_identity_and_foreign_root_are_refused_before_any_work(self):
        cases: tuple[dict[str, str], ...] = (
            {"version": "0.1.37-rc.1"}, {"commit": "abc"}, {"repository": "no-slash"})
        for overrides in cases:
            with self.subTest(overrides=overrides):
                result = self.run_builder(*self.fixture.build_arguments(self.scratch, **overrides))
                self.assertEqual(result.exit_code, 1)
                self.assertIn("candidate_field_invalid", result.output)
                self.assertFalse((self.scratch / "work").exists())
        self.fixture.require_resolved("foreign source root creation")
        foreign = self.scratch / "elsewhere"
        foreign.mkdir()
        result = self.build(**{"source-root": str(foreign)})
        self.assertEqual(result.exit_code, 1)
        self.assertIn("source_root_not_harness", result.output)

    def test_paths_inside_the_source_or_already_present_are_refused_without_harm(self):
        inside = self.build(**{"output-dir": str(self.fixture.repository / "payload")})
        self.assertIn("build_path_inside_source", inside.output)
        self.assertFalse((self.fixture.repository / "payload").exists())
        existing = self.scratch / "payload"
        existing.mkdir()
        (existing / "keep.txt").write_text("keep")
        self.assert_refused_existing(self.build())
        self.assertEqual((existing / "keep.txt").read_text(), "keep")

    def assert_refused_existing(self, result):
        self.assertEqual(result.exit_code, 1)
        self.assertIn("build_directory_unavailable", result.output)
        self.assertFalse((self.scratch / "work").exists())

    def test_receipt_aliasing_either_owned_tree_is_refused_before_any_effect(self):
        link = self.scratch / "link.json"
        link.symlink_to(self.scratch / "payload" / "candidate-manifest.json")
        aliases = {
            "manifest": self.scratch / "payload" / "candidate-manifest.json",
            "checksums": self.scratch / "payload" / "checksums.txt",
            "payload directory": self.scratch / "payload",
            "scratch file": self.scratch / "work" / "receipt.json",
            "scratch clone": self.scratch / "work" / "clone" / "receipt.json",
            "scratch directory": self.scratch / "work",
            "symlink to the manifest": link,
        }
        for name, receipt in aliases.items():
            with self.subTest(alias=name):
                result = self.build(receipt=str(receipt))
                self.assertEqual(result.exit_code, 1, result.output)
                self.assertIn("build_receipt_inside_owned_tree", result.output)
                self.assertEqual([path.name for path in self.scratch.iterdir()], ["link.json"])
                self.assertEqual(self.fixture.tool_environment_names(), set())

    def test_receipt_outside_both_trees_in_a_new_directory_is_accepted(self):
        result = self.build(receipt=str(self.scratch / "evidence" / "build.json"))
        self.assertEqual((result.exit_code, result.output), (0, ""))
        self.assertEqual(json.loads((self.scratch / "evidence" / "build.json").read_text())["verdict"], "pass")

    def test_wrong_go_toolchain_or_goroot_is_refused(self):
        self.fixture.set_mode("go", "old")
        self.assert_refused(self.build(), "go_toolchain_pin_mismatch")
        (self.scratch / "receipt.json").unlink()
        self.fixture.set_mode("go", "foreign-root")
        self.assert_refused(self.build(), "go_root_path_mismatch")

    def test_each_corrupt_or_missing_build_output_is_refused(self):
        cases = {
            ("goreleaser", "fail"): ("command_failed", "goreleaser-release"),
            ("goreleaser", "drop-archive"): ("goreleaser_output_missing", None),
            ("goreleaser", "extra-checksum"): ("checksum_entries_not_exact", None),
            ("goreleaser", "corrupt-checksum"): ("archive_checksum_mismatch", None),
            ("goreleaser", "missing-pueue"): ("release_binary_missing", None),
            ("goreleaser", "wrong-revision"): ("go_vcs_revision_mismatch", None),
            ("goreleaser", "modified"): ("go_vcs_modified", None),
            ("npm", "wrong-name"): ("npm_pack_output_invalid", None),
            ("npm", "stray-file"): ("npm_pack_destination_unexpected", None),
            ("npm", "wrong-checksums"): ("npm_pack_checksums_mismatch", None),
            ("npm", "missing-launcher"): ("npm_pack_launchers_mismatch", None),
        }
        for (tool, mode), (code, stage) in cases.items():
            with self.subTest(tool=tool, mode=mode):
                self.fixture.clear_modes()
                self.fixture.set_mode(tool, mode)
                self.assert_refused(self.build(), code, stage=stage)
                (self.scratch / "receipt.json").unlink()

    def test_missing_required_argument_is_a_usage_error(self):
        result = self.run_builder("build", "--version", support.VERSION)
        self.assertEqual(result.exit_code, 2)


class RetryLoopReuseRegressionTests(unittest.TestCase):
    """A real retry loop stops mutating and building once its first build leaves an unknown closure.

    Each loop runs once over a dedicated fixture. The builder's command owner reports one unknown
    closure instead of starting the child, and Popen refuses and records launches; the retained
    synthetic trees are removed only after zero launches were proven.
    """

    def refuse_launch(self, *arguments, **keywords):
        self.launches.append(arguments)
        raise AssertionError("a real child must not launch in a retry-loop regression")

    def unknown_closure(self, argv, environment, **keywords):
        self.builds.append(argv)
        raise BoundedCommandError(CommandFailure.TIMEOUT)

    def run_loop(self, name):
        self.launches: list[tuple] = []
        self.builds: list[list[str]] = []
        tree = FixtureTree.open(prefix="candidate-loop-fixture", label="candidate loop fixture")
        # Registered before the fixture's own Git, so a failed setup is still disposed and reported.
        self.addCleanup(tree.dispose)
        fixture = support.CandidateFixture(tree)

        class Loop(RefusalTests):
            pass

        Loop.fixture = fixture
        inner = Loop(name)
        self.addCleanup(self.remove_proven, inner, tree)
        result = unittest.TestResult()
        with patch.object(support, "run_bounded_command", side_effect=self.unknown_closure), \
                patch.object(operations.subprocess, "Popen", side_effect=self.refuse_launch), \
                contextlib.redirect_stderr(io.StringIO()):
            inner.run(result)
        self.assertEqual(self.launches, [])
        self.assertFalse(result.wasSuccessful())
        first = tree.unresolved
        assert isinstance(first, VerificationError)
        self.assertEqual((first.code, first.stage), ("command_timeout", "fixture-cli"))
        self.assertIs(inner.case.unresolved, first)
        return fixture, inner.case.root

    def remove_proven(self, inner, tree):
        """Dispose both owners; remove a retained one only after zero launches were proven."""
        owners = [owner for owner in (getattr(inner, "case", None), tree) if owner is not None]
        with contextlib.redirect_stderr(io.StringIO()):
            retained = [owner for owner in owners if not owner.dispose()]
        if self.launches:
            return
        for owner in retained:
            owner.remove_retained()

    def test_dirty_source_loop_never_writes_the_source_again_after_an_unknown_build(self):
        fixture, _scratch = self.run_loop("test_dirty_or_untracked_source_is_refused")
        self.assertFalse((fixture.repository / "stray.txt").exists(), "the loop wrote the source again")
        self.assertEqual((fixture.repository / "go.sum").read_text(), "changed\n")
        self.assertEqual(len(self.builds), 1)

    def test_malformed_identity_loop_never_builds_again_after_an_unknown_build(self):
        _fixture, scratch = self.run_loop("test_malformed_identity_and_foreign_root_are_refused_before_any_work")
        self.assertEqual(len(self.builds), 1, "the loop built again beneath an unknown closure")
        self.assertFalse((scratch / "elsewhere").exists())


class RetryLoopSetupFailureTests(unittest.TestCase):
    """run_loop disposes its fixture tree even when the fixture's own Git setup fails.

    A dedicated inner retry-loop case runs the real run_loop and doCleanups. The fixture Git
    command owner reports one failure instead of starting Git, Popen refuses and records launches,
    and FixtureTree.open is passed through so the created tree can be checked; a tree still on
    disk afterwards is removed by its created identity only after zero launches were proven.
    """

    def setUp(self):
        self.baseline = open_descriptors()
        self.launches: list[tuple] = []
        self.trees: list[FixtureTree] = []
        self.addCleanup(self.remove_proven)

    def refuse_launch(self, *arguments, **keywords):
        self.launches.append(arguments)
        raise AssertionError("a real child must not launch in a setup-failure control")

    def remove_proven(self):
        if self.launches:
            return
        for tree in self.trees:
            if tree.root.exists():
                with contextlib.redirect_stderr(io.StringIO()):
                    removed = tree.dispose()
                if not removed:
                    tree.remove_retained()

    def run_loop_setup(self, failure):
        """Run the real run_loop in a dedicated inner case whose fixture Git reports ``failure``."""
        open_tree = FixtureTree.open

        def recorded(*arguments, **keywords):
            tree = open_tree(*arguments, **keywords)
            self.trees.append(tree)
            return tree

        class Loop(RetryLoopReuseRegressionTests):
            def test_setup(inner):
                inner.run_loop("test_dirty_or_untracked_source_is_refused")

        inner = Loop("test_setup")
        result = unittest.TestResult()
        report = io.StringIO()
        with patch.object(FixtureTree, "open", recorded), \
                patch.object(source_checkout, "command", side_effect=failure) as owner, \
                patch.object(support, "command", owner), \
                patch.object(operations.subprocess, "Popen", side_effect=self.refuse_launch), \
                contextlib.redirect_stderr(report):
            inner.run(result)
        owner.assert_called_once()
        self.assertEqual(self.launches, [])
        self.assertEqual(len(self.trees), 1)
        ((_, trace),) = result.errors
        self.assertIn(failure.code, trace)
        return self.trees[0], report.getvalue()

    def test_closed_setup_failure_removes_the_loop_fixture(self):
        tree, report = self.run_loop_setup(VerificationError("command_start_failed", "fixture-git"))
        self.assertFalse(tree.root.exists(), "a closed setup failure left the loop fixture behind")
        self.assertIsNone(tree.unresolved)
        self.assertNotIn("retained", report)
        self.assertEqual(open_descriptors(), self.baseline)

    def test_unknown_setup_failure_retains_the_loop_fixture_with_its_fact(self):
        failure = VerificationError("command_termination_failed", "fixture-git")
        tree, report = self.run_loop_setup(failure)
        self.assertIn(f"candidate loop fixture retained (command_termination_failed): {tree.root}", report,
                      "an unknown setup failure was not disposed and reported")
        self.assertTrue(tree.root.is_dir())
        self.assertIs(tree.unresolved, failure)
        self.assertEqual(open_descriptors(), self.baseline)


if __name__ == "__main__":
    unittest.main()
