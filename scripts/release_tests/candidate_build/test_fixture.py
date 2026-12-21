"""Git fixture identity, child closure and detached maintenance."""

import contextlib
import io
import json
import os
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
from scripts.acceptance.processes.control.contracts import BoundedCommandResult
from scripts.acceptance.evidence.source import VerificationError


class FixtureIdentityTests(FixtureCase):
    def test_fixture_exposes_the_git_tree_and_a_native_tool_path(self):
        self.assertRegex(self.fixture.tree, r"^[0-9a-f]{40}$")
        self.assertEqual(self.fixture.environment()["PATH"].split(os.pathsep)[0], str(self.fixture.tools / "bin"))


class FixtureGitClosureTests(unittest.TestCase):
    """The fixture Git runner reports an unproven child closure to the owning FixtureTree before the error escapes.

    The canonical command owner is replaced by a finite fake that raises one error object, and the
    canonical Popen entry point refuses and records launches; synthetic retained trees are removed
    only after zero launches were proven.
    """

    UNRESOLVED = "command_termination_failed"

    def setUp(self):
        self.baseline = open_descriptors()
        self.launches: list[tuple] = []
        self.zero_launches = False
        self.checking_retention = False
        self.addCleanup(self.remove_synthetic_tree)
        self.tree = FixtureTree.open(prefix="candidate-git-closure", label="candidate git closure")
        self.addCleanup(self.tree.dispose)

    def remove_synthetic_tree(self):
        if self.zero_launches and not self.checking_retention and self.tree.root.exists() \
                and not self.tree.dispose():
            self.tree.remove_retained()

    def refuse_launch(self, *arguments, **keywords):
        self.launches.append(arguments)
        raise AssertionError("a real child must not launch in a closure test")

    def attempt(self, action, failure):
        """Run ``action`` against a fake command owner that raises ``failure``; return what escaped."""
        with patch.object(source_checkout, "command", side_effect=failure) as owner, \
                patch.object(support, "command", owner), \
                patch.object(operations.subprocess, "Popen", side_effect=self.refuse_launch):
            try:
                with self.assertRaises(VerificationError) as caught:
                    action()
            finally:
                self.zero_launches = not self.launches
        owner.assert_called_once()
        self.assertEqual(self.launches, [])
        self.assertIs(caught.exception, failure)

    def settle(self, *, retained):
        """Run the registered cleanups, then check the disposition and that every pin was consumed."""
        self.checking_retention = True
        try:
            with contextlib.redirect_stderr(io.StringIO()):
                self.assertTrue(self.doCleanups())
            self.assertEqual(open_descriptors(), self.baseline)
            self.assertEqual(self.tree.root.is_dir(), retained)
            self.assertEqual(self.tree.dispose(), not retained)
        finally:
            self.checking_retention = False
            self.remove_synthetic_tree()
        self.assertFalse(self.tree.root.exists())

    def direct_action(self):
        repository = self.tree.root / "repository"
        repository.mkdir()
        return lambda: source_checkout.git(repository, "status", tree=self.tree)

    def setup_action(self):
        return lambda: support.CandidateFixture(self.tree)

    def check_unresolved(self, action):
        failure = VerificationError(self.UNRESOLVED, "fixture-git")
        self.attempt(action, failure)
        self.assertIs(self.tree.unresolved, failure)
        self.settle(retained=True)
        self.assertIs(self.tree.unresolved, failure)

    def check_closed(self, action):
        failure = VerificationError("command_failed", "fixture-git")
        self.attempt(action, failure)
        self.assertIsNone(self.tree.unresolved)
        self.settle(retained=False)

    def test_unresolved_closure_of_a_direct_git_call_retains_the_owning_tree(self):
        self.check_unresolved(self.direct_action())

    def test_unresolved_closure_during_fixture_setup_retains_the_owning_tree(self):
        self.check_unresolved(self.setup_action())

    def test_unresolved_closure_during_restore_retains_the_owning_tree(self):
        fixture = support.CandidateFixture(self.tree)
        self.check_unresolved(fixture.restore)

    def test_unresolved_closure_of_the_renderer_retains_the_case_and_its_fixture(self):
        fixture = support.CandidateFixture(self.tree)
        case = FixtureTree.open(self.tree.root, prefix="candidate-render-case", label="candidate render case")
        self.addCleanup(case.dispose)
        failure = VerificationError(self.UNRESOLVED, "fixture-render")
        self.attempt(lambda: fixture.render(case, "v0.1.37", case.root / "checksums.txt"), failure)
        self.assertIs(case.unresolved, failure)
        self.assertIs(self.tree.unresolved, failure)
        self.settle(retained=True)

    def test_restoration_beneath_an_unresolved_child_is_refused_without_any_command(self):
        fixture = support.CandidateFixture(self.tree)
        fixture.set_mode("go", "old")
        failure = VerificationError(self.UNRESOLVED, "fixture-git")
        self.attempt(lambda: source_checkout.git(fixture.repository, "status", tree=self.tree), failure)
        with patch.object(source_checkout, "command") as owner, \
                patch.object(support, "command", owner), \
                patch.object(operations.subprocess, "Popen", side_effect=self.refuse_launch):
            try:
                for restoration in (fixture.restore, fixture.clear_modes):
                    with self.subTest(restoration=restoration.__name__):
                        with self.assertRaisesRegex(RuntimeError, "no proven closure"):
                            restoration()
            finally:
                self.zero_launches = not self.launches
        owner.assert_not_called()
        self.assertEqual((fixture.tools / "modes" / "go").read_text(), "old")
        self.assertIs(self.tree.unresolved, failure)
        self.settle(retained=True)

    def reuse_fixture(self):
        fixture = support.CandidateFixture(self.tree)
        fixture.set_mode("go", "old")
        case = FixtureTree.open(self.tree.root, prefix="candidate-reuse-case", label="candidate reuse case")
        self.addCleanup(case.dispose)
        return fixture, case

    def reuse(self, fixture, case, receipt, *, refused):
        """Set a mode, launch the builder and run an in-process build against finite fake owners."""
        callbacks = []
        actions = {"set_mode": lambda: fixture.set_mode("go", "foreign-root"),
                   "builder": lambda: fixture.builder(case, "build", "--receipt", str(receipt)),
                   "run_in_process": lambda: fixture.run_in_process(case, lambda: callbacks.append("build"), receipt)}
        with patch.object(support, "run_bounded_command", return_value=BoundedCommandResult(1, b"")) as owner, \
                patch.object(operations.subprocess, "Popen", side_effect=self.refuse_launch):
            try:
                for name, action in actions.items():
                    with self.subTest(action=name):
                        if refused:
                            with self.assertRaisesRegex(RuntimeError, "no proven closure"):
                                action()
                        else:
                            action()
            finally:
                self.zero_launches = not self.launches
        return owner.call_count, callbacks

    def test_mutation_and_reuse_beneath_an_unresolved_child_are_refused_without_any_effect(self):
        fixture, case = self.reuse_fixture()
        stale = case.root / "receipt.json"
        stale.write_text(json.dumps({"verdict": "fail", "failure": {"code": self.UNRESOLVED, "stage": "x"},
                                     "cleanup": {"dispositions": {"scratch": "retained"}}}))
        failure = VerificationError(self.UNRESOLVED, "fixture-git")
        self.attempt(lambda: source_checkout.git(fixture.repository, "status", tree=self.tree), failure)
        self.assertEqual(self.reuse(fixture, case, stale, refused=True), (0, []))
        self.assertEqual((fixture.tools / "modes" / "go").read_text(), "old")
        self.assertIsNone(case.unresolved)
        self.assertIs(self.tree.unresolved, failure)
        self.settle(retained=True)

    def test_mutation_and_reuse_of_a_resolved_fixture_proceed(self):
        fixture, case = self.reuse_fixture()
        self.assertEqual(self.reuse(fixture, case, case.root / "absent.json", refused=False), (1, ["build"]))
        self.assertEqual((fixture.tools / "modes" / "go").read_text(), "foreign-root")
        self.assertEqual((case.unresolved, self.tree.unresolved), (None, None))
        self.settle(retained=False)

    def test_closed_failure_of_a_direct_git_call_leaves_the_tree_removable(self):
        self.check_closed(self.direct_action())

    def test_closed_failure_during_fixture_setup_leaves_the_tree_removable(self):
        self.check_closed(self.setup_action())


class FixtureGitMaintenanceTests(unittest.TestCase):
    def test_fixture_git_starts_no_maintenance_child_even_when_forced_to_the_foreground(self):
        tree = FixtureTree.open(prefix="candidate-git-probe", label="candidate git probe")
        self.addCleanup(tree.dispose)
        repository, trace = tree.root / "repository", tree.root / "trace2.jsonl"
        repository.mkdir()
        with patch.dict(source_checkout.GIT_ENVIRONMENT, {"GIT_TRACE2_EVENT": str(trace)}):
            source_checkout.git(repository, "init", "--quiet", tree=tree)
            # Foreground is forced in this probe only, so a maintenance child would finish before cleanup.
            commit = ["-c", "maintenance.autoDetach=false", "commit", "--allow-empty", "--quiet", "-m", "probe"]
            source_checkout.git(repository, *commit, tree=tree)
        events = [json.loads(line) for line in trace.read_text().splitlines()]
        commits = [event["sid"] for event in events
                   if event["event"] == "start" and "commit" in event["argv"]
                   and "maintenance.autoDetach=false" in event["argv"]]
        self.assertEqual(len(commits), 1)
        self.assertIn({"event": "exit", "code": 0}, [{"event": event["event"], "code": event.get("code")}
                                                      for event in events if event["sid"] == commits[0]])
        children = [event["argv"] for event in events if event["event"] == "child_start"]
        self.assertFalse([argv for argv in children if "maintenance" in argv], children)


if __name__ == "__main__":
    unittest.main()
