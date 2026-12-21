"""Builder command boundary and cleanup after failed observation."""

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
from scripts.release_tests.release_fixture import FixtureTree
from scripts.acceptance.testing.resources import open_descriptors
from scripts.acceptance.processes.control import run as operations
from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import BoundedCommandResult
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.acceptance.evidence.source import VerificationError


class BuilderBoundaryTests(unittest.TestCase):
    """CandidateFixture.builder over dedicated trees: nothing here touches the shared class fixture.

    The bounded command owner is replaced by finite fake results, and the canonical
    Popen entry point refuses and records every launch. Only after zero launches are
    proven are the synthetic retained trees removed, by the shared identity-pinned path.
    """

    def setUp(self):
        self.baseline = open_descriptors()
        self.launches: list[tuple] = []
        self.launch_free = False
        self.checking_retention = False
        self.addCleanup(self.remove_synthetic_trees)
        self.outer = FixtureTree.open(prefix="candidate-boundary-fixture", label="candidate boundary fixture")
        self.addCleanup(self.outer.dispose)
        self.fixture = support.CandidateFixture(self.outer)
        self.case = FixtureTree.open(self.outer.root, prefix="candidate-boundary-case",
                                     label="candidate boundary case")
        self.addCleanup(self.case.dispose)
        self.arguments = self.fixture.build_arguments(self.case.root)
        self.receipt_path = self.case.root / "receipt.json"

    def remove_synthetic_trees(self):
        """Remove retained synthetic trees, but only after zero launches were proven."""
        if not self.launch_free or self.checking_retention:
            return
        for tree in (self.case, self.outer):
            if tree.root.exists() and not tree.dispose():
                tree.remove_retained()

    def refuse_launch(self, *arguments, **keywords):
        self.launches.append(arguments)
        raise AssertionError("a real child must not launch in a boundary test")

    def run_builder(self, *, fake):
        """Run the real builder wrapper with a fake command owner; return what it raised, if anything."""
        failure = None
        with patch.object(support, "run_bounded_command", side_effect=fake) as owner, \
                patch.object(operations.subprocess, "Popen", side_effect=self.refuse_launch):
            try:
                try:
                    self.fixture.builder(self.case, *self.arguments)
                except VerificationError as error:
                    failure = error
            finally:
                # Recorded on every exit while the oracle is installed, so a failure inside the
                # builder after the owners were marked unresolved still allows synthetic cleanup.
                self.launch_free = not self.launches
        owner.assert_called_once()
        self.assertEqual(self.launches, [])
        return failure

    def fake_receipt(self, receipt, *, exit_code=1):
        def fake(argv, environment, **keywords):
            self.receipt_path.write_text(json.dumps(receipt))
            return BoundedCommandResult(exit_code, b"candidate build failed: fixture\n")
        return fake

    def settle(self, *, retained):
        """Run the registered case and containing-owner cleanups, then check disposition and pins."""
        stderr = io.StringIO()
        self.checking_retention = True
        try:
            with contextlib.redirect_stderr(stderr):
                self.assertTrue(self.doCleanups())
            self.assertEqual(open_descriptors(), self.baseline)
            for tree in (self.case, self.outer):
                self.assertEqual(tree.root.is_dir(), retained)
                self.assertEqual(tree.dispose(), not retained)
                self.assertEqual(tree.unresolved is not None, retained)
                self.assertEqual(f"{tree.label} retained" in stderr.getvalue(), retained)
        finally:
            self.checking_retention = False
            self.remove_synthetic_trees()
        self.assertFalse(self.case.root.exists() or self.outer.root.exists())
        self.assertEqual(self.case.unresolved is not None, retained)

    def test_unresolved_failure_from_the_command_owner_retains_both_owners(self):
        failure = self.run_builder(fake=BoundedCommandError(CommandFailure.TIMEOUT))
        self.assertEqual((failure.code, failure.stage), ("command_timeout", "fixture-cli"))
        self.settle(retained=True)
        assert isinstance(self.case.unresolved, VerificationError)
        assert isinstance(self.outer.unresolved, VerificationError)
        self.assertEqual((self.case.unresolved.code, self.outer.unresolved.code),
                         ("command_timeout", "command_timeout"))

    def test_terminal_receipt_with_an_unresolved_code_retains_both_owners(self):
        receipt = {"verdict": "fail", "failure": {"code": "command_termination_failed", "stage": "x"},
                   "cleanup": {"dispositions": {"scratch": "retained", "payload": "retained"}}}
        self.assertIsNone(self.run_builder(fake=self.fake_receipt(receipt)))
        self.settle(retained=True)
        assert isinstance(self.outer.unresolved, VerificationError)
        self.assertEqual(self.outer.unresolved.code, "command_termination_failed")

    def test_failed_build_that_retained_a_tree_retains_both_owners(self):
        receipt = {"verdict": "fail", "failure": {"code": "build_unexpected_error", "stage": "x"},
                   "cleanup": {"dispositions": {"scratch": "retained", "payload": "retained"}}}
        self.assertIsNone(self.run_builder(fake=self.fake_receipt(receipt)))
        self.settle(retained=True)
        unresolved = self.case.unresolved
        if not isinstance(unresolved, VerificationError):
            self.fail(f"nested builder retained a {type(unresolved).__name__}, not a VerificationError")
        self.assertEqual(unresolved.stage, "nested-builder")

    def test_closed_failure_does_not_retain_either_owner(self):
        receipt = {"verdict": "fail", "failure": {"code": "command_failed", "stage": "x"},
                   "cleanup": {"dispositions": {"scratch": "removed", "payload": "removed"}}}
        self.assertIsNone(self.run_builder(fake=self.fake_receipt(receipt)))
        self.settle(retained=False)

    def test_successful_build_with_a_retained_payload_does_not_retain_either_owner(self):
        receipt = {"verdict": "pass", "failure": None,
                   "cleanup": {"dispositions": {"scratch": "removed", "payload": "retained"}}}
        self.assertIsNone(self.run_builder(fake=self.fake_receipt(receipt, exit_code=0)))
        self.settle(retained=False)


class BuilderGuardRegressionTests(unittest.TestCase):
    """An unexpected failure inside the builder after both owners were marked unresolved."""

    def test_synthetic_trees_are_removed_when_the_builder_fails_after_observing_closure(self):
        reached = {"guarded call": False, "injection": False}
        original = support.CandidateFixture._observe

        def observe_then_fail(fixture, error, case):
            original(fixture, error, case)
            reached["injection"] = True
            raise AssertionError("injected failure after observation")

        def command_owner(argv, environment, **keywords):
            reached["guarded call"] = True
            raise BoundedCommandError(CommandFailure.TIMEOUT)

        class Inner(BuilderBoundaryTests):
            def test_failure_after_observation(inner):
                with patch.object(support.CandidateFixture, "_observe", observe_then_fail):
                    inner.run_builder(fake=command_owner)

        inner = Inner("test_failure_after_observation")
        self.addCleanup(self.remove_leftovers, inner, reached)
        before = open_descriptors()
        result = unittest.TestResult()
        stderr = io.StringIO()
        with contextlib.redirect_stderr(stderr):
            inner.run(result)
        self.assertEqual((result.testsRun, result.errors), (1, []))
        ((_, trace),) = result.failures
        self.assertIn("injected failure after observation", trace)
        self.assertEqual(reached, {"guarded call": True, "injection": True})
        self.assertEqual(inner.launches, [])
        self.assertTrue(inner.launch_free)
        self.assertEqual(open_descriptors(), before)
        for tree in (inner.case, inner.outer):
            self.assertFalse(tree.root.exists())
            assert isinstance(tree.unresolved, VerificationError)
            self.assertEqual(tree.unresolved.code, "command_timeout")
            self.assertIn(f"{tree.label} retained (command_timeout)", stderr.getvalue())

    def remove_leftovers(self, inner, reached):
        """Red-run hygiene: remove the inner synthetic trees only after independent positive proof."""
        proven = (all(reached.values()) and inner.launches == [] and hasattr(inner, "arguments"))
        if not proven:
            return
        for tree in (inner.case, inner.outer):
            if tree.root.exists() and not tree.dispose():
                tree.remove_retained()


if __name__ == "__main__":
    unittest.main()
