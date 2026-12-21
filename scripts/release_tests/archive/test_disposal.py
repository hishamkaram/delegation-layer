"""Close all fixture resources even after a cleanup fault."""

from __future__ import annotations

from collections.abc import Callable, Generator
import contextlib
import errno
import os
from pathlib import Path
import subprocess
import sys
import traceback
import unittest
from unittest.mock import patch

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_tests.release_fixture import FixtureTree
from scripts.release_verification import contract as archive_contract
from scripts.acceptance.testing.resources import open_descriptors
from scripts.release_tests.archive import fixture as archive
from scripts.acceptance.evidence import source as release_commands


class PreparedCleanupFailureTests(unittest.TestCase):
    """``prepared()`` keeps a cleanup fault's identity and never lets it replace an earlier failure.

    No child launches here; the refusing launch recorder proves it. The fixture tree is disposed for
    real before an injected fault is raised, so every control also proves the remaining callbacks
    ran and every pin was consumed.
    """

    def setUp(self):
        self.baseline = open_descriptors()
        self.environment = dict(os.environ)
        self.runner = release_commands.run_bounded_command
        self.fixture = archive.ArchiveCase()
        self.cleanup_fault = OSError(errno.EIO, "release archive fixture cleanup fault")
        self.faulted: list[FixtureTree] = []
        self.launches: list[object] = []
        launches = patch.object(subprocess, "Popen", side_effect=self.refuse_launch)
        launches.start()
        self.addCleanup(launches.stop)

    def refuse_launch(self, argv: object, **options: object) -> None:
        self.launches.append(argv)
        raise AssertionError("a cleanup control must not launch a child")

    @contextlib.contextmanager
    def failing_dispose(self) -> Generator[None]:
        """Each archive fixture tree is disposed for real, then reports ``cleanup_fault``."""
        dispose = FixtureTree.dispose

        def dispose_then_fail(tree: FixtureTree) -> bool:
            removed = dispose(tree)
            if tree.label == "release archive fixture":
                self.faulted.append(tree)
                raise self.cleanup_fault
            return removed

        with patch.object(FixtureTree, "dispose", dispose_then_fail):
            yield

    def failure_of(self, body: Callable[[], None]) -> BaseException:
        with self.failing_dispose():
            try:
                with self.fixture.prepared():
                    body()
            except BaseException as error:
                return error
        self.fail("prepared() hid the cleanup fault")

    def assertEveryCallbackRan(self) -> None:
        self.assertEqual(self.faulted, [self.fixture.tree])
        self.assertFixtureCleanedOnce()

    def assertFixtureCleanedOnce(self) -> None:
        """Every fixture cleanup ran exactly once, and a later unittest backstop repeats none of them."""
        self.assertEqual(self.launches, [])
        self.assertFalse(self.fixture.root.exists())
        self.assertEqual(dict(os.environ), self.environment)
        self.assertIs(release_commands.run_bounded_command, self.runner)
        self.assertEqual(open_descriptors(), self.baseline)
        faulted = list(self.faulted)
        with self.failing_dispose():
            self.assertTrue(self.fixture.doCleanups())
        self.assertEqual(self.faulted, faulted)

    def assertCleanupFault(self, error: BaseException | None, frame: str = "dispose_then_fail") -> None:
        self.assertIs(error, self.cleanup_fault)
        self.assertEqual(self.cleanup_fault.errno, errno.EIO)
        frames = [entry.name for entry in traceback.extract_tb(self.cleanup_fault.__traceback__)]
        self.assertIn(frame, frames)

    def test_cleanup_only_failure_propagates_the_actual_error(self):
        error = self.failure_of(lambda: None)
        self.assertIs(error, self.cleanup_fault, "a cleanup-only failure must propagate the actual error")
        self.assertCleanupFault(error)
        self.assertEveryCallbackRan()

    def test_setup_failure_stays_primary_and_chains_the_cleanup_fault(self):
        setup_fault = RuntimeError("release archive fixture setUp fault")
        with patch.object(archive_contract, "expected_archive", side_effect=setup_fault):
            error = self.failure_of(lambda: None)
        self.assertIs(error, setup_fault, "a setUp failure must stay the primary error")
        self.assertCleanupFault(error.__cause__)
        self.assertEveryCallbackRan()

    def test_body_failure_stays_primary_and_keeps_its_own_cause(self):
        cause = KeyError("body cause")
        body_fault = AssertionError("fixture body fault")

        def body() -> None:
            raise body_fault from cause

        error = self.failure_of(body)
        self.assertIs(error, body_fault, "a body failure must stay the primary error")
        group = error.__cause__
        self.assertIsInstance(group, BaseExceptionGroup)
        assert isinstance(group, BaseExceptionGroup)
        self.assertEqual(len(group.exceptions), 2)
        self.assertIs(group.exceptions[0], cause)
        self.assertCleanupFault(group.exceptions[1])
        self.assertEveryCallbackRan()

    def test_a_failing_callback_still_lets_every_later_callback_run(self):
        later: list[str] = []
        attempts: list[str] = []

        def fail_first() -> None:
            attempts.append("fail_first")
            raise self.cleanup_fault

        try:
            with self.fixture.prepared():
                # Last in, first out: the failing callback runs before the sentinel and the fixture's own.
                self.fixture.cleanup.callback(later.append, "sentinel")
                self.fixture.cleanup.callback(fail_first)
        except BaseException as error:
            raised = error
        else:
            self.fail("prepared() hid the cleanup fault")
        self.assertEqual(later, ["sentinel"], "a callback after a failing one must still run")
        self.assertIs(raised, self.cleanup_fault)
        self.assertCleanupFault(raised, frame="fail_first")
        self.assertEqual(self.faulted, [])
        self.assertFixtureCleanedOnce()
        self.assertEqual((attempts, later), (["fail_first"], ["sentinel"]))


if __name__ == "__main__":
    unittest.main()
