"""Legacy default path exercises installed binaries."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest
from unittest import mock

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.release_tests.release_fixture import FixtureTree
from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.release_verification.defaults import exercise_default_path
from scripts.release_verification.executables import inspect_binaries
from scripts.acceptance.evidence import source as commands
from scripts.release_verification.installation import BINARIES
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.receipt import new_receipt
from scripts.release_tests.candidate_install.distribution import fake_binary
from scripts.release_tests.candidate_install.children import observed_children
from scripts.release_tests.fault import ChildFault, settle_retained
from scripts.release_tests.candidate_install.brew.fixture import VERSION, TAG, DARWIN


class LegacyDefaultPathTest(unittest.TestCase):
    """The flat archive layout keeps its three PATH resolutions, error codes and command order."""

    def setUp(self) -> None:
        self.tree = FixtureTree.open(prefix="candidate-brew-legacy", label="legacy default path fixture")
        self.addCleanup(self.tree.dispose)
        self.bin = self.tree.root / "bin"
        self.bin.mkdir()
        for name in BINARIES:
            path = self.bin / name
            path.write_bytes(fake_binary(name, VERSION))
            path.chmod(0o755)
        self.receipt = new_receipt("legacy", TAG, "a" * 40)
        self.paths = inspect_binaries(self.bin, self.receipt)

    def exercise(self, home_name: str = "home") -> None:
        home = self.tree.root / home_name
        home.mkdir()
        with observed_children(self.tree):
            exercise_default_path(self.paths, self.bin, self.receipt, VERSION, DARWIN, home, cwd=self.tree.root)

    def test_flat_layout_runs_by_name_in_the_legacy_order(self):
        self.exercise()
        self.assertEqual([item["name"] for item in self.receipt["commands"]], [
            "delegate-version", "pueue-version", "pueued-version", "delegate-providers",
            "delegate-capabilities", "delegate-default-supervisor-status"])
        self.assertTrue(all(item["argv"][0] in {"delegate", "pueue", "pueued"} for item in self.receipt["commands"]))
        self.assertEqual(self.receipt["default_path_observation"]["observed_state"], "not_initialized")

    def test_each_name_must_resolve_from_the_one_directory(self):
        for name in ("delegate", "pueue", "pueued"):
            with self.subTest(name):
                moved = self.tree.root / f"moved-{name}"
                moved.mkdir()
                (self.bin / name).rename(moved / name)
                with self.assertRaises(VerificationError) as caught:
                    self.exercise(f"home-{name}")
                self.assertEqual((caught.exception.code, caught.exception.stage),
                                 ("binary_path_mismatch", f"resolve-{name}"))
                (moved / name).rename(self.bin / name)

    def test_an_unproven_default_path_child_retains_the_tree(self):
        fault = ChildFault(lambda argv: argv[:1] == ["delegate"])
        with mock.patch.object(commands, "run_bounded_command", fault), \
                self.assertRaises(VerificationError) as caught:
            self.exercise()
        self.assertEqual((caught.exception.code, caught.exception.stage), ("command_timeout", "delegate-version"))
        self.assertIs(type(self.tree.unresolved), BoundedCommandError)
        assert isinstance(self.tree.unresolved, BoundedCommandError)
        self.assertIs(self.tree.unresolved.reason, CommandFailure.TIMEOUT)
        settle_retained(self, self.tree, fault, (self.tree.root / "home", self.bin))


if __name__ == "__main__":
    unittest.main()
