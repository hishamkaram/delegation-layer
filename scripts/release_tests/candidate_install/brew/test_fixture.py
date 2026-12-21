"""Brew fixture ownership when child closure is uncertain."""

from __future__ import annotations

import contextlib
import io
from pathlib import Path
import sys
import unittest
from unittest import mock

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.processes.control import run as operations
from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_tests.candidate_install.brew.fixture import BrewCase


class FixtureLifetimeTest(BrewCase):
    """A real child's unresolved failure reaches the fixture tree, which then retains it."""

    def test_an_unresolved_child_failure_retains_the_tree_until_zero_launches_are_proven(self):
        injected = VerificationError("command_timeout", "delegate-version")

        def timed_out(receipt, name, argv, env, **options):
            raise injected

        self.recording.execute = timed_out
        refusal = AssertionError("no child may launch in a synthetic closure fault")
        with mock.patch.object(operations.subprocess, "Popen", mock.Mock(side_effect=refusal)) as launches:
            with self.assertRaises(VerificationError) as caught:
                self.observe()
        self.assertIs(caught.exception, injected)
        self.assertIs(self.tree.unresolved, injected)
        self.assertEqual(self.recording.names()[-1], "delegate-version")
        with contextlib.redirect_stderr(io.StringIO()) as stderr:
            self.assertFalse(self.tree.dispose())
        self.assertIn(f"(command_timeout): {self.tree.root}", stderr.getvalue())
        self.assertTrue(self.layout.root.is_dir())
        self.assertEqual(launches.call_count, 0)
        self.tree.remove_retained()
        self.assertFalse(self.tree.root.exists())

    def test_an_original_unconverted_command_failure_retains_the_tree(self):
        injected = BoundedCommandError(CommandFailure.TERMINATION_TIMEOUT)

        def unconverted(receipt, name, argv, env, **options):
            raise injected

        self.recording.execute = unconverted
        refusal = AssertionError("no child may launch in a synthetic closure fault")
        with mock.patch.object(operations.subprocess, "Popen", mock.Mock(side_effect=refusal)) as launches:
            with self.assertRaises(BoundedCommandError) as caught:
                self.observe()
        self.assertIs(caught.exception, injected)
        self.assertIs(self.tree.unresolved, injected)
        with contextlib.redirect_stderr(io.StringIO()) as stderr:
            self.assertFalse(self.tree.dispose())
        self.assertIn(f"(command_termination_timeout): {self.tree.root}", stderr.getvalue())
        self.assertEqual(launches.call_count, 0)
        self.tree.remove_retained()
        self.assertFalse(self.tree.root.exists())


if __name__ == "__main__":
    unittest.main()
