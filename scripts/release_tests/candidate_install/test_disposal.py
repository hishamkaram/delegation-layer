"""Lease exclusion across private root cleanup."""

from __future__ import annotations

from collections.abc import Sequence
import errno
import fcntl
from pathlib import Path
import os
import sys
import unittest
from unittest import mock

repository_root = str(Path(__file__).resolve().parents[3])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.testing.resources import open_descriptors
from scripts.acceptance.private_cli import commands as commands
from scripts.acceptance.private_cli.leases import disposal as leases
from scripts.acceptance.private_cli import root_cleanup as root_cleanup
from scripts.acceptance.private_cli import supervisor as supervisor
from scripts.acceptance.private_cli.packaged_defaults import AdmittedTask
from scripts.acceptance.private_cli.packaged_defaults import InstalledBootstrap
from scripts.acceptance.private_cli.packaged_defaults import isolated_default_state_path
from scripts.acceptance.private_cli.packaged_defaults import register_installed_default
from scripts.acceptance.private_cli.packaged_defaults import shutdown_installed_default
from scripts.acceptance.processes.observation import wait_until
from scripts.acceptance.processes.operations import Processes
from scripts.release_verification.candidate_install import bootstrap as bootstrap
from scripts.release_verification.candidate_install import disposal as bootstrap_disposal
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_tests.candidate_install.probe import ROOT_ID, TASK_ID, ProbeCase, ELECTION, CLOSURE


# The canonical validator, kept to refuse a state root that is gone; cases otherwise replace its closure read.
REAL_AUTHORIZE = root_cleanup.authorize_managed_lifetime_closure


HOLDER = """
import fcntl, os, sys, time
descriptor = os.open(sys.argv[1], os.O_RDWR | os.O_NOFOLLOW)
fcntl.flock(descriptor, fcntl.LOCK_EX)
open(sys.argv[2], "x").close()
deadline = time.monotonic() + 30
while not os.path.exists(sys.argv[3]):
    if time.monotonic() >= deadline:
        sys.exit(3)
    time.sleep(0.01)
"""


BARRIER_SECONDS = 10


def election_free(state: Path) -> bool:
    """Probe the election lock from a fresh open; this process's own held lease reads as busy too."""
    descriptor = os.open(state / ".supervisor" / ELECTION, os.O_RDWR | os.O_NOFOLLOW)
    try:
        fcntl.flock(descriptor, fcntl.LOCK_EX | fcntl.LOCK_NB)
        return True
    except BlockingIOError:
        return False
    finally:
        os.close(descriptor)


class DisposalLeaseTests(ProbeCase):
    """One DisposalLeases owner spans the verification: held from authorized shutdown through the owned delete.

    The shutdown, the lease flocks, the owned root and its canonical remover are real; only the closure
    read and the daemon stop are replaced. The capture launch guard is lifted for the one owned child.
    """

    def setUp(self) -> None:
        super().setUp()
        self.guard.stop()
        self.processes = Processes(self.tree.root / "processes", {"PATH": "/usr/bin:/bin"})
        self.holders = 0
        self.opened: list[Path] = []
        real_open = leases._open_held_disposal

        def counted_open(state):
            self.opened.append(state)
            return real_open(state)

        for patcher in (
                mock.patch.object(leases, "_open_held_disposal", counted_open),
                mock.patch.object(supervisor, "authorize_managed_lifetime_closure", return_value=CLOSURE),
                mock.patch.object(supervisor, "shutdown_observed_supervisor"),
                mock.patch.object(supervisor, "private_shutdown_closed", return_value=False),
                mock.patch.object(supervisor, "private_shutdown_evidence", return_value=(1, Path("endpoint"), (1, 2))),
                mock.patch.object(supervisor, "shutdown_custody_roots", return_value=()),
                mock.patch.object(commands, "run_json", return_value={"root_id": ROOT_ID, "supervisor_owner": {
                    "action": "stop-owner", "state": "not_initialized"}})):
            patcher.start()
            self.addCleanup(patcher.stop)

    def closed_turn(self, installed, ledger, *, disposal, after=None, config=False) -> InstalledBootstrap:
        """The shared core's shutdown step on a real state root: registered, authorized, shut down, entry dropped.

        ``config`` also writes the private config a dispatched supervisor has, which its pending closer requires.
        """
        cleanup = register_installed_default(installed, ledger)
        cleanup["task_ids"].append(TASK_ID)
        self.make_state(installed)
        if config:
            installed.config.write_text("fixture\n")
        admitted = AdmittedTask(root_id=ROOT_ID, task_id=TASK_ID, commands={}, pair=self.installed)
        task = shutdown_installed_default(
            installed, admitted, cleanup, ledger, capture_root=None, disposal=disposal)
        if after is not None:
            after(installed, disposal)
        return InstalledBootstrap(
            root_id=ROOT_ID, task_id=TASK_ID, delegate=self.target.binaries.delegate, runner=self.target.binaries.delegate_run,
            client=self.target.binaries.pueue, daemon=self.target.binaries.pueued, outcome="committed",
            worker_result=task["worker_wait"]["result"], termination_cause="completed", scope_empty=True)

    def shut_down_core(self, *, after=None):
        def run(installed, *, supervisor_cleanups, capture_root, disposal=None):
            self.disposals.append(disposal)
            return self.closed_turn(installed, supervisor_cleanups, disposal=disposal, after=after)
        return mock.patch.object(bootstrap, "prove_installed_default_bootstrap", run)

    def hold_election(self, state: Path):
        """Start an owned child that holds the state's election lock until released; return its release."""
        self.holders += 1
        ready = self.tree.root / f"ready-{self.holders}"
        release = self.tree.root / f"release-{self.holders}"
        lock = state / ".supervisor" / ELECTION
        lock.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        lock.touch(mode=0o600)
        process = self.processes.start(
            "election-holder", [sys.executable, "-I", "-c", HOLDER, lock, ready, release], self.tree.root)

        def stop() -> None:
            release.touch()
            process.wait(timeout=BARRIER_SECONDS)

        self.addCleanup(stop)
        wait_until(lambda: ready.exists() or process.poll() is not None, BARRIER_SECONDS, "election holder entry")
        self.assertTrue(ready.exists(), "the election holder exited before holding the lock")
        return stop

    def test_the_lease_taken_at_shutdown_is_held_through_the_owned_delete_without_reopening(self):
        at_delete: list[tuple[bool, bool]] = []
        real_remove = root_cleanup.remove_private_acceptance_root

        def observed(token, entries, managed_state_roots: Sequence[tuple[Path, Sequence[str]]] = (),
                     *, disposal=None, deadline=None):
            self.assertEqual(len(managed_state_roots), 1)
            state, _task_ids = managed_state_roots[0]
            self.assertIsNotNone(disposal)
            if disposal is None:
                self.fail("shutdown did not retain its disposal lease")
            at_delete.append((disposal.holds(state), election_free(state)))
            return real_remove(token, entries, managed_state_roots, disposal=disposal, deadline=deadline)

        with self.shut_down_core(), mock.patch.object(
                bootstrap_disposal, "remove_private_acceptance_root", observed, create=True):
            observation = self.probe(self.target)
        self.assertEqual(observation.task_id, TASK_ID)
        self.assertEqual(at_delete, [(True, False)])
        self.assertEqual(len(self.disposals), 1)
        (state,) = self.opened
        self.assertEqual(state, isolated_default_state_path(self.locations["bootstrap_root"] / "h"))
        self.assertFalse(self.locations["bootstrap_root"].exists())
        self.assertEqual((self.facts()["status"], self.facts()["root_disposition"]), ("verified", "removed"))
        self.assertFalse(self.owner().holds(state))

    def test_an_owned_child_holding_the_election_refuses_the_delete_and_retains_the_root(self):
        stops = []

        def hold_late(installed, disposal):
            if disposal is not None:
                disposal.release(installed.state)
            stops.append(self.hold_election(installed.state))

        before = open_descriptors()
        with self.shut_down_core(after=hold_late), self.assertRaises(VerificationError) as caught:
            self.probe(self.target)
        error = caught.exception
        for stop in stops:
            stop()
        self.assertEqual(open_descriptors(), before, "the probe left owned directory pins open")
        self.assertEqual(error.code, "candidate_bootstrap_cleanup_failed")
        facts = self.facts()
        self.assertEqual((facts["status"], facts["root_disposition"]), ("cleanup-failed", "retained"))
        self.assertIn("disposal lease " + ELECTION, facts["disposal_failure"]["message"])
        root = self.locations["bootstrap_root"]
        self.assertTrue(all((root / name).is_dir() for name in ("c", "h", "p", "w", "r")))
        self.assertFalse(self.owner().holds(isolated_default_state_path(root / "h")))

    def test_a_state_root_renamed_after_the_core_returns_is_refused_and_the_root_is_retained(self):
        sibling = []

        def rename_state(installed, _disposal):
            sibling.append(installed.state.with_name("delegation-layer-moved"))
            os.rename(installed.state, sibling[0])

        with self.shut_down_core(after=rename_state), mock.patch.object(
                root_cleanup, "authorize_managed_lifetime_closure", REAL_AUTHORIZE):
            error = self.call(VerificationError)
        self.assertEqual(error.code, "candidate_bootstrap_cleanup_failed")
        facts = self.facts()
        self.assertEqual((facts["status"], facts["root_disposition"]), ("cleanup-failed", "retained"))
        self.assertEqual(facts["disposal_failure"]["type"], "AcceptanceFailure")
        self.assertNotIn("task_id", facts)
        self.assertTrue((sibling[0] / ".supervisor").is_dir())
        root = self.locations["bootstrap_root"]
        self.assertTrue(all((root / name).is_dir() for name in ("c", "h", "p", "w", "r")))

    def test_a_daemon_stop_fault_after_acquisition_recovers_under_the_exact_held_lease(self):
        conflicts: list[str] = []
        real_wait = leases.wait_until

        def bounded_wait(predicate, **kwargs):
            """A fresh transition-lock open conflicts with this process's own held lease; bound it, do not wait."""
            if not predicate():
                conflicts.append(kwargs["description"])
                raise TimeoutError("fresh lock open conflicted with the probe's own held lease")
            return real_wait(lambda: True, **kwargs)

        events: list[str] = []
        stops = iter((RuntimeError("daemon stop failed"), None))

        def stop_owner(_delegate, _env, arguments, **_options):
            state = Path(arguments[1])
            self.assertFalse(self.owner().holds(state), "owner drain must run outside disposal locks")
            events.append("owner")
            return {"root_id": ROOT_ID, "supervisor_owner": {"action": "stop-owner", "state": "not_initialized"}}

        def stop_daemon(*_args, **_kwargs):
            self.assertTrue(self.owner().holds(self.opened[-1]))
            events.append("daemon")
            outcome = next(stops)
            if outcome is not None:
                raise outcome

        def failing_core(installed, *, supervisor_cleanups, capture_root, disposal=None):
            self.disposals.append(disposal)
            return self.closed_turn(installed, supervisor_cleanups, disposal=disposal, config=True)

        with mock.patch.object(bootstrap, "prove_installed_default_bootstrap", failing_core), \
                mock.patch.object(supervisor, "shutdown_observed_supervisor", stop_daemon), \
                mock.patch.object(commands, "run_json", stop_owner), \
                mock.patch.object(leases, "wait_until", bounded_wait):
            error = self.call(VerificationError)
        self.assertEqual(conflicts, [])
        self.assertEqual(error.code, "candidate_bootstrap_failed")
        facts = self.facts()
        self.assertEqual(facts["failure"], {"type": "RuntimeError", "message": "daemon stop failed"})
        self.assertNotIn("cleanup_failures", facts)
        self.assertNotIn("unresolved_ownership", facts)
        state = isolated_default_state_path(self.locations["bootstrap_root"] / "h")
        self.assertEqual(self.opened, [state])
        self.assertEqual(events, ["owner", "daemon", "daemon"])
        self.assertEqual(facts["root_disposition"], "retained")
        self.assertTrue(self.locations["bootstrap_root"].is_dir())
        self.assertFalse(self.owner().holds(self.opened[0]))
        self.assertTrue(election_free(self.opened[0]))

    def test_a_failed_attempt_keeps_the_root_and_its_original_fault_and_frees_the_lease(self):
        def failed(_installed, _disposal):
            raise RuntimeError("collect did not publish success")

        with self.shut_down_core(after=failed):
            error = self.call(VerificationError)
        self.assertEqual(error.code, "candidate_bootstrap_failed")
        facts = self.facts()
        self.assertEqual(facts["failure"], {"type": "RuntimeError", "message": "collect did not publish success"})
        self.assertEqual(facts["root_disposition"], "retained")
        root = self.locations["bootstrap_root"]
        self.assertTrue(root.is_dir())
        state = isolated_default_state_path(root / "h")
        self.assertTrue(election_free(state))
        self.assertFalse(self.owner().holds(state))

    def test_an_interrupted_attempt_keeps_the_root_and_frees_the_lease(self):
        def interrupted(_installed, _disposal):
            raise KeyboardInterrupt

        with self.shut_down_core(after=interrupted):
            self.call(KeyboardInterrupt)
        self.assertEqual((self.facts()["status"], self.facts()["root_disposition"]), ("interrupted", "retained"))
        state = isolated_default_state_path(self.locations["bootstrap_root"] / "h")
        self.assertTrue(election_free(state))
        self.assertFalse(self.owner().holds(state))

    def owner(self) -> leases.DisposalLeases:
        """The one disposal owner the probe passed to the shared core."""
        self.assertEqual(len(self.disposals), 1)
        self.assertIsInstance(self.disposals[0], leases.DisposalLeases)
        return self.disposals[0]

    def failing_release(self):
        real = leases.DisposalLeases.release_all

        def release_all(owner):
            real(owner)
            raise OSError(errno.EIO, "close failed")
        return mock.patch.object(leases.DisposalLeases, "release_all", release_all)

    def test_a_lease_close_fault_after_the_delete_reports_cleanup_failed_with_the_actual_removal(self):
        with self.shut_down_core(), self.failing_release():
            error = self.call(VerificationError)
        self.assertEqual(error.code, "candidate_bootstrap_cleanup_failed")
        facts = self.facts()
        self.assertEqual((facts["status"], facts["root_disposition"]), ("cleanup-failed", "removed"))
        self.assertEqual(facts["lease_release_failure"]["type"], "OSError")
        self.assertFalse(self.locations["bootstrap_root"].exists())

    def test_a_lease_close_fault_never_replaces_the_original_failure(self):
        def failed(_installed, _disposal):
            raise RuntimeError("collect did not publish success")

        with self.shut_down_core(after=failed), self.failing_release():
            error = self.call(VerificationError)
        self.assertEqual(error.code, "candidate_bootstrap_failed")
        facts = self.facts()
        self.assertEqual(facts["failure"]["message"], "collect did not publish success")
        self.assertEqual(facts["root_disposition"], "retained")
        self.assertEqual(facts["lease_release_failure"]["type"], "OSError")
        self.assertTrue(self.locations["bootstrap_root"].is_dir())


if __name__ == "__main__":
    unittest.main()
