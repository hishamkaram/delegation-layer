"""Release archive fixture protection against failed or uncertain child starts."""

from __future__ import annotations

import contextlib
import io
from pathlib import Path
import subprocess
import sys
import unittest
from unittest.mock import patch

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_tests.release_fixture import FixtureTree
from scripts.acceptance.testing.resources import open_descriptors
from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.release_tests.archive import fixture as archive
from scripts.release_tests.archive.start import delegate_version, StartFault


class ReleaseArchiveOwnershipTests(unittest.TestCase):
    def setUp(self):
        self.baseline = open_descriptors()

    def verify_with(self, fixture: archive.ArchiveCase, fault: StartFault, code: CommandFailure) -> None:
        """Run the real verifier CLI under ``fault``, then the fixture's teardown and registered cleanups."""
        with contextlib.redirect_stderr(io.StringIO()), fixture.prepared():
            with patch.object(subprocess, "Popen", side_effect=fault):
                self.assertEqual(fixture.verify(), 1)
            failure = fixture.load_receipt()["failure"]
        self.assertEqual((failure["code"], failure["stage"]), (code.value, "delegate-version"))

    def test_unknown_child_wait_retains_the_fixture_until_closure_is_proven(self):
        fixture = archive.ArchiveCase()
        fault = StartFault(delegate_version, subprocess.TimeoutExpired(["delegate"], 0))
        self.verify_with(fixture, fault, CommandFailure.TIMEOUT)
        self.assertTrue(fixture.root.is_dir(), "an unknown child Wait must retain the archive fixture")
        error = fixture.tree.unresolved
        self.assertIsInstance(error, BoundedCommandError)
        assert isinstance(error, BoundedCommandError)
        self.assertIs(error.reason, CommandFailure.TIMEOUT)
        self.assertFalse(fixture.tree.dispose())
        self.assertEqual(open_descriptors(), self.baseline)
        self.assertTrue(fault.closed())
        fixture.tree.remove_retained()
        self.assertFalse(fixture.root.exists())

    def test_containing_owner_observes_the_placed_fixture_child(self):
        outer = FixtureTree.open(prefix="release-archive-container", label="release archive container")
        self.addCleanup(outer.dispose)
        fixture = archive.ArchiveCase(parent=outer.root, containing=(outer,))
        fault = StartFault(delegate_version, subprocess.TimeoutExpired(["delegate"], 0))
        self.verify_with(fixture, fault, CommandFailure.TIMEOUT)
        self.assertEqual(fixture.root.parent, outer.root)
        self.assertIsNotNone(outer.unresolved, "a containing owner must observe the placed fixture child")
        self.assertIs(outer.unresolved, fixture.tree.unresolved)
        with contextlib.redirect_stderr(io.StringIO()):
            self.assertFalse(outer.dispose())
        self.assertTrue(fixture.root.is_dir())
        self.assertEqual(open_descriptors(), self.baseline)
        self.assertTrue(fault.closed())
        fixture.tree.remove_retained()
        outer.remove_retained()
        self.assertFalse(outer.root.exists())

    def test_closed_child_failure_removes_the_fixture(self):
        fixture = archive.ArchiveCase()
        fault = StartFault(delegate_version, FileNotFoundError("delegate"))
        self.verify_with(fixture, fault, CommandFailure.START_FAILED)
        self.assertIsNone(fixture.tree.unresolved)
        self.assertFalse(fixture.root.exists())
        self.assertTrue(fixture.tree.dispose())
        self.assertEqual(open_descriptors(), self.baseline)
        self.assertTrue(fault.closed())


if __name__ == "__main__":
    unittest.main()
