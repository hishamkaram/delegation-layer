"""One pending supervisor closer and terminal ownership."""

from __future__ import annotations

from contextlib import redirect_stdout
import io
from pathlib import Path
import sys
import tempfile
import time
import unittest
from types import SimpleNamespace
from unittest import mock

repository_root = str(Path(__file__).resolve().parents[3])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.testing.invalid_calls import invoke_invalid
from scripts.acceptance.directories import operations as operations
from scripts.acceptance.private_cli.capacity import entry as capacity_entry
from scripts.acceptance.private_cli import commands as commands
from scripts.acceptance.private_cli import finalization as finalization
from scripts.acceptance.private_cli.leases import disposal as leases
from scripts.acceptance.private_cli import packaged_defaults as packaged_defaults
from scripts.acceptance.private_cli import supervisor as supervisor
from scripts.acceptance.private_cli.fixture.records import FixtureInstallation
from scripts.acceptance.private_cli.receipt import AcceptanceReceipt
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.private_cli.fixture.lifetime import FixtureLifetime
from scripts.acceptance.private_cli.fixture.lifetime import SupervisorCleanup
from scripts.acceptance.private_cli.fixture.lifetime import PredecessorCleanup
from scripts.acceptance.private_cli.packaged_defaults import INSTALLED_BINARIES
from scripts.acceptance.private_cli.packaged_defaults import AdmittedTask
from scripts.acceptance.private_cli.packaged_defaults import register_installed_default
from scripts.acceptance.private_cli.packaged_defaults import shutdown_installed_default
from scripts.release_verification.candidate_install import bootstrap as bootstrap
from scripts.release_tests.candidate_install.probe import ROOT_ID, TASK_ID, ProbeCase, CLOSURE


class PendingSupervisorCloserTests(unittest.TestCase):
    """One ordinary pending-supervisor closer serves the finalizer and the install bootstrap probe."""

    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="delegate-pending-closer-")
        self.addCleanup(temporary.cleanup)
        self.config = Path(temporary.name) / "pueue.yml"
        self.pending: SupervisorCleanup = {"delegate": Path("delegate"), "client": Path("pueue"), "config": self.config, "env": {}, "state": Path(temporary.name),
                        "task_ids": [TASK_ID]}
        self.ledger: list[SupervisorCleanup | PredecessorCleanup] = [self.pending]

    def test_an_absent_config_is_no_closure_and_keeps_the_entry(self):
        with mock.patch.object(supervisor, "close_private_root", side_effect=RuntimeError("unverified")) as down:
            with self.assertRaisesRegex(RuntimeError, "unverified"):
                supervisor.shutdown_pending_private_supervisor(
                self.pending, self.ledger, capture_root=None)
        down.assert_called_once()
        self.assertEqual(self.ledger, [self.pending])

    def test_a_failed_shutdown_keeps_the_entry_and_a_verified_one_removes_it(self):
        self.config.write_text("fixture\n")
        with mock.patch.object(supervisor, "close_private_root", side_effect=RuntimeError("unverified")):
            with self.assertRaisesRegex(RuntimeError, "unverified"):
                supervisor.shutdown_pending_private_supervisor(self.pending, self.ledger, capture_root=None)
        self.assertEqual(self.ledger, [self.pending])
        closure = {"root_id": ROOT_ID, "tasks": {}}
        with mock.patch.object(supervisor, "close_private_root", return_value=closure) as down:
            self.assertIs(supervisor.shutdown_pending_private_supervisor(
                self.pending, self.ledger, capture_root=None), closure)
        self.assertIs(down.call_args.args[0], self.pending)
        self.assertEqual(tuple(down.call_args.args[0]["task_ids"]), (TASK_ID,))
        self.assertEqual(self.ledger, [])

    def test_the_finalizer_and_the_bootstrap_probe_share_the_one_closer(self):
        self.assertIs(finalization.shutdown_pending_private_supervisor,
                      supervisor.shutdown_pending_private_supervisor)
        self.assertIs(bootstrap.shutdown_pending_private_supervisor,
                      supervisor.shutdown_pending_private_supervisor)
        lifetime = FixtureLifetime(
            supervisor_cleanups=self.ledger, capture_token=mock.Mock(spec=operations.OwnedDirectory))
        errors = []
        disposal = object()
        with mock.patch.object(finalization, "shutdown_pending_private_supervisor",
                               side_effect=RuntimeError("unverified")) as closer:
            self.assertEqual(
                finalization.shutdown_supplemental_supervisors(errors, lifetime, disposal=disposal), frozenset())
        closer.assert_called_once_with(
            self.pending, self.ledger, capture_root=lifetime.capture_token, disposal=disposal,
            reader=None, deadline=None, closed_roots=lifetime.closed_roots)
        self.assertEqual(len(errors), 1)
        self.assertIn("private supervisor shutdown remained unverified", str(errors[0]))


class TerminalOwnerShutdownTests(ProbeCase):
    """The real installed-default consumer retains its ledger until both owned actors close."""

    def setUp(self) -> None:
        super().setUp()
        self.disposal = leases.DisposalLeases()
        self.addCleanup(self.disposal.release_all)
        self.state = self.tree.root / "terminal-state"
        self.installation = packaged_defaults.InstalledDefaults(
            delegate=self.target.delegate, supervisor_directory=self.installed,
            executables=tuple((name, self.installed / name) for name in INSTALLED_BINARIES),
            env={"HOME": str(self.parent)}, state=self.state, workspace=self.tree.root,
            brief=self.tree.root / "brief.md", response_directory=self.tree.root)
        self.ledger: list[SupervisorCleanup] = []
        self.cleanup = register_installed_default(self.installation, self.ledger)
        self.cleanup["task_ids"].append(TASK_ID)
        self.make_state(self.installation)
        self.installation.config.write_text("fixture\n")
        self.admitted = AdmittedTask(root_id=ROOT_ID, task_id=TASK_ID, commands={}, pair=self.installed)
        self.events: list[str] = []
        self.reply: dict[str, object] = {"root_id": ROOT_ID, "supervisor_owner": {
            "action": "stop-owner", "state": "serving_released", "process_closure": "pending",
            "startup": {"sequence": 1, "epoch": "c" * 32, "intent_sha256": "d" * 64},
            "process": {"pid": 31415, "start_token": "selected-start"}}}
        self.stop = self.patch(commands, "run_json", side_effect=self.stop_owner)
        self.canonical = self.patch(supervisor, "authorize_managed_lifetime_closure", return_value=CLOSURE)
        self.patch(supervisor, "shutdown_custody_roots", return_value=())
        self.patch(supervisor, "private_shutdown_evidence", return_value=(27182, Path("endpoint"), (1, 2)))
        self.daemon_present = True
        self.daemon = self.patch(supervisor, "shutdown_observed_supervisor", side_effect=self.close_daemon)
        self.absence = mock.Mock(side_effect=self.owner_gone)
        self.patch(supervisor, "private_daemon_process_gone",
                   side_effect=lambda pid, deadline, **options: not self.daemon_present if pid == 27182
                   else self.absence(pid, deadline, **options))
        self.patch(supervisor, "private_shutdown_endpoint_closed", return_value=True)
        self.patch(supervisor.time, "sleep")

    def patch(self, target, name, **options):
        patcher = mock.patch.object(target, name, **options)
        self.addCleanup(patcher.stop)
        return patcher.start()

    def stop_owner(self, delegate, _env, arguments, **options):
        self.assertEqual(delegate, self.target.delegate)
        self.assertEqual(arguments, ["--root", str(self.state), "supervisor", "stop-owner", "--json"])
        self.assertIsNone(options["timeout"])
        self.assertEqual(options["expected"], (0, 1, 3))
        self.assertFalse(self.disposal.holds(self.state))
        self.assertEqual(self.ledger, [self.cleanup])
        self.events.append("stop")
        return self.reply

    def close_daemon(self, *_args, **_options):
        self.assertTrue(self.disposal.holds(self.state))
        self.assertEqual(self.ledger, [self.cleanup])
        self.events.append("daemon")
        self.daemon_present = False

    def owner_gone(self, pid, deadline, *, capture_root):
        self.assertEqual(pid, 31415)
        self.assertIsNone(capture_root)
        self.assertGreater(deadline, time.monotonic())
        self.assertEqual(self.ledger, [self.cleanup])
        self.events.append("owner-absent")
        return True

    def shutdown(self):
        return shutdown_installed_default(self.installation, self.admitted, self.cleanup, self.ledger,
                                          capture_root=None, disposal=self.disposal)

    def test_installed_default_stops_owner_before_daemon_and_drops_ledger_only_after_pid_absence(self):
        self.shutdown()
        self.assertEqual(self.events, ["stop", "daemon", "owner-absent"])
        self.stop.assert_called_once()
        self.assertEqual(self.ledger, [])
        self.assertTrue(self.disposal.holds(self.state))

    def test_pending_failure_cleanup_uses_the_same_protocol_and_original_deadline(self):
        deadline = time.monotonic() + 1
        supervisor.shutdown_pending_private_supervisor(self.cleanup, self.ledger, capture_root=None,
                                                       disposal=self.disposal, deadline=deadline)
        self.assertEqual(self.events, ["stop", "daemon", "owner-absent"])
        self.assertEqual(self.stop.call_args.kwargs["deadline"], deadline)
        self.assertEqual(self.absence.call_args.args[1], deadline)
        self.assertEqual(self.ledger, [])

    def test_daemon_failure_and_successor_never_replace_the_original_selected_owner(self):
        self.daemon.side_effect = RuntimeError("first daemon stop failed")
        with self.assertRaisesRegex(RuntimeError, "first daemon stop failed"):
            self.shutdown()
        selected = self.cleanup["owner"]
        self.assertIsNotNone(selected)
        self.assertEqual(self.cleanup["root_id"], ROOT_ID)
        self.assertTrue(self.disposal.holds(self.state))
        # The public current-owner endpoint would now select O2. Resume must never ask it.
        self.reply = {"root_id": ROOT_ID, "supervisor_owner": {
            "action": "stop-owner", "state": "serving_released", "process_closure": "pending",
            "startup": {"sequence": 2, "epoch": "e" * 32, "intent_sha256": "f" * 64},
            "process": {"pid": 31416, "start_token": "successor-start"}}}
        self.daemon.side_effect = self.close_daemon
        observations = iter((False, True))
        def absent(pid, deadline, *, capture_root):
            self.owner_gone(pid, deadline, capture_root=capture_root)
            self.assertIs(self.cleanup["owner"], selected)
            return next(observations)
        self.absence.side_effect = absent
        supervisor.shutdown_pending_private_supervisor(self.cleanup, self.ledger, capture_root=None,
                                                       disposal=self.disposal)
        self.stop.assert_called_once()
        self.assertEqual(self.events, ["stop", "daemon", "owner-absent", "owner-absent"])
        self.assertEqual(self.ledger, [])

    def test_pending_resume_rejects_changed_root_before_daemon_or_process_observation(self):
        self.daemon.side_effect = RuntimeError("first daemon stop failed")
        with self.assertRaisesRegex(RuntimeError, "first daemon stop failed"):
            self.shutdown()
        selected = self.cleanup["owner"]
        self.canonical.return_value = {**CLOSURE, "root_id": "f" * 32}
        with self.assertRaisesRegex(RuntimeError, "originally selected root"):
            supervisor.shutdown_pending_private_supervisor(self.cleanup, self.ledger, capture_root=None,
                                                           disposal=self.disposal)
        self.stop.assert_called_once()
        self.daemon.assert_called_once()
        self.absence.assert_not_called()
        self.assertIs(self.cleanup["owner"], selected)
        self.assertEqual(self.ledger, [self.cleanup])

    def test_owner_acknowledgement_keeps_the_ledger_while_actual_pid_absence_is_pending(self):
        observations = iter((False, False, True))
        def absent(pid, deadline, *, capture_root):
            self.owner_gone(pid, deadline, capture_root=capture_root)
            self.assertTrue(self.disposal.holds(self.state))
            return next(observations)
        self.absence.side_effect = absent
        self.shutdown()
        self.assertEqual(self.events, ["stop", "daemon", "owner-absent", "owner-absent", "owner-absent"])
        self.stop.assert_called_once()
        self.assertEqual(self.ledger, [])

    def test_busy_foreign_and_malformed_owner_results_keep_ledger_and_never_shutdown_daemon(self):
        responses: tuple[dict[str, object], ...] = (
            {"root_id": ROOT_ID, "supervisor_owner": {"action": "stop-owner", "state": "busy"}},
            {**self.reply, "root_id": "f" * 32},
            {"root_id": ROOT_ID, "supervisor_owner": {"action": "stop-owner", "state": "serving_released"}},
        )
        original = self.cleanup.copy()
        for response in responses:
            with self.subTest(response=response):
                self.cleanup = original.copy()
                self.ledger[:] = [self.cleanup]
                self.reply = response
                with self.assertRaises(RuntimeError):
                    self.shutdown()
                self.assertEqual(self.ledger, [self.cleanup])
                self.daemon.assert_not_called()
                self.absence.assert_not_called()
                self.assertFalse(self.disposal.holds(self.state))

    def test_absent_config_still_stops_and_observes_the_selected_owner(self):
        self.installation.config.unlink()
        self.daemon_present = False
        self.shutdown()
        self.assertEqual(self.events, ["stop", "owner-absent"])
        self.daemon.assert_not_called()
        self.assertEqual(self.ledger, [])
        self.assertTrue(self.disposal.holds(self.state))

    def test_warm_legacy_without_resident_still_closes_daemon_with_config_present(self):
        self.reply = {"root_id": ROOT_ID, "supervisor_owner": {"action": "stop-owner", "state": "not_initialized"}}
        self.shutdown()
        self.assertEqual(self.events, ["stop", "daemon"])
        self.absence.assert_not_called()
        self.assertEqual(self.ledger, [])

    def test_unknown_owner_absence_retains_pending_failure_ledger_and_original_error(self):
        self.absence.side_effect = RuntimeError("selected owner presence is uncertain")
        with self.assertRaisesRegex(RuntimeError, "selected owner presence is uncertain"):
            supervisor.shutdown_pending_private_supervisor(self.cleanup, self.ledger, capture_root=None,
                                                           disposal=self.disposal)
        self.stop.assert_called_once()
        self.assertEqual(self.events, ["stop", "daemon"])
        self.assertEqual(self.ledger, [self.cleanup])
        self.assertTrue(self.disposal.holds(self.state))

    def test_public_readiness_observer_runs_before_stop_and_never_after_it(self):
        deadline = time.monotonic() + 1
        observer = mock.Mock(side_effect=lambda *_args: self.events.append("readiness") or ROOT_ID)
        with mock.patch.object(supervisor, "disposal_ready_now", return_value=None):
            supervisor.shutdown_terminal_private_supervisor(
                self.target.delegate, self.installed / "pueue", self.installation.config, self.installation.env,
                state=self.state, task_ids=(TASK_ID,), capture_root=None, disposal=self.disposal,
                deadline=deadline, observe=observer, supervisor_cleanups=self.ledger)
        self.assertEqual(self.events, ["readiness", "stop", "daemon", "owner-absent"])
        observer.assert_called_once_with(TASK_ID, deadline)
        self.stop.assert_called_once()

    def test_completed_terminal_root_reuses_existing_closed_root_proof_after_later_recording_failure(self):
        lifetime = FixtureLifetime(delegate=self.target.delegate, private_config=self.installation.config,
                                   attempted_task_ids=[TASK_ID], disposal=self.disposal)
        deadline = time.monotonic() + 1
        closure = supervisor.shutdown_terminal_private_supervisor(
            self.target.delegate, self.installed / "pueue", self.installation.config, self.installation.env,
            state=self.state, task_ids=(TASK_ID,), capture_root=None, disposal=self.disposal,
            deadline=deadline, closed_roots=lifetime.closed_roots, supervisor_cleanups=self.ledger)
        recorded = lifetime.closed_roots[self.state]
        self.assertIsNotNone(recorded)
        if recorded is None:
            self.fail("terminal closure lost its held disposal proof")
        self.assertIs(recorded["closure"], closure)
        self.assertIs(recorded["disposal"], self.disposal.require_held(self.state))
        errors = []
        finalization.shutdown_primary_supervisor(
            SimpleNamespace(pueue=self.installed / "pueue"), errors, None, lifetime, True, False,
            predecessor_roots=frozenset(), deadline=deadline, disposal=self.disposal)
        self.assertEqual(errors, [])
        self.stop.assert_called_once()
        self.daemon.assert_called_once()
        self.absence.assert_called_once()

    def test_lost_response_after_stop_effect_never_selects_a_successor_on_failure_cleanup(self):
        def lost_response(*args, **options):
            self.stop_owner(*args, **options)
            raise ValueError("released owner response was not valid JSON")
        self.stop.side_effect = lost_response
        with self.assertRaisesRegex(ValueError, "not valid JSON"):
            self.shutdown()
        self.assertEqual(self.cleanup["owner"], "unresolved")
        self.assertEqual(self.cleanup["root_id"], ROOT_ID)
        self.reply = {"root_id": ROOT_ID, "supervisor_owner": {
            "action": "stop-owner", "state": "serving_released",
            "startup": {"sequence": 2, "epoch": "e" * 32, "intent_sha256": "f" * 64},
            "process": {"pid": 31416, "start_token": "successor-start"}}}
        self.stop.side_effect = self.stop_owner
        with self.assertRaisesRegex(RuntimeError, "stop outcome unknown for terminal root"):
            supervisor.shutdown_pending_private_supervisor(self.cleanup, self.ledger, capture_root=None,
                                                           disposal=self.disposal)
        self.stop.assert_called_once()
        self.daemon.assert_not_called()
        self.absence.assert_not_called()
        self.assertEqual(self.ledger, [self.cleanup])
        facts: dict[str, object] = {}
        unresolved = bootstrap._publish_unresolved(self.ledger, facts)
        self.assertEqual(unresolved[0]["owner"], "unresolved")
        self.assertEqual(unresolved[0]["root_id"], ROOT_ID)

    def test_verified_daemon_close_then_owner_wait_fault_resumes_original_pid_without_daemon_command(self):
        self.absence.side_effect = RuntimeError("owner observation failed after daemon close")
        with self.assertRaisesRegex(RuntimeError, "owner observation failed"):
            self.shutdown()
        evidence = self.cleanup["daemon"]
        self.assertEqual(evidence, (27182, Path("endpoint"), (1, 2)))
        self.assertEqual(self.ledger, [self.cleanup])
        self.assertTrue(self.disposal.holds(self.state))
        self.assertFalse(self.daemon_present)
        self.absence.side_effect = self.owner_gone
        with mock.patch.object(supervisor, "private_shutdown_evidence",
                               side_effect=AssertionError("closed daemon metadata was reopened")):
            supervisor.shutdown_pending_private_supervisor(self.cleanup, self.ledger, capture_root=None,
                                                           disposal=self.disposal)
        self.stop.assert_called_once()
        self.daemon.assert_called_once()
        self.assertIs(self.cleanup["daemon"], evidence)
        self.assertEqual(self.events, ["stop", "daemon", "owner-absent"])
        self.assertEqual(self.ledger, [])

    def test_finalizer_suppresses_public_observer_for_every_attempted_stop_value(self):
        subject: supervisor.SelectedOwnerSubject = {"startup": {"sequence": 1, "epoch": "c" * 32, "intent_sha256": "d" * 64},
                   "process": {"pid": 31415, "start_token": "selected-start"}}
        for progress in (None, "unresolved", subject):
            with self.subTest(progress=progress):
                pending = self.cleanup.copy()
                pending["root_id"] = ROOT_ID
                pending["owner"] = progress
                observer = mock.Mock(side_effect=AssertionError("public observer ran after stop attempt"))
                lifetime = FixtureLifetime(private_config=self.installation.config, env=self.installation.env,
                                           managed_state_roots=[(self.state, [TASK_ID])], primary_observer=observer,
                                           supervisor_cleanups=[pending], disposal=self.disposal)
                self.canonical.side_effect = [AcceptanceFailure("not ready yet"), CLOSURE]
                errors = []
                _binding, ready, _deadline, failed = finalization.release_fixture_workers(
                    SimpleNamespace(scenario="capacity"), errors, lifetime, False, disposal=self.disposal)
                self.assertTrue(ready)
                self.assertFalse(failed)
                self.assertEqual(errors, [])
                observer.assert_not_called()
        self.stop.assert_not_called()

    def test_capacity_partial_terminal_failure_hands_same_selection_to_one_finalizer_route(self):
        self.ledger.clear()
        lifetime = FixtureLifetime(
            base=self.tree.root, delegate=self.target.delegate, private_config=self.installation.config,
            env=self.installation.env, old_libexec=self.installed, upgraded_libexec=self.installed,
            gate=self.tree.root / "capacity-gate", managed_state_roots=[(self.state, [TASK_ID])],
            attempted_task_ids=[TASK_ID], disposal=self.disposal)
        self.addCleanup(lambda: lifetime.release_gate.release() if lifetime.release_gate is not None else None)
        fixture = FixtureInstallation(
            delegate_binary=self.target.delegate, runner_binary=self.target.binaries.delegate_run,
            upgraded_delegate_binary=self.target.delegate, upgraded_runner_binary=self.target.binaries.delegate_run,
            pueue_binary=self.target.binaries.pueue, pueued_binary=self.target.binaries.pueued,
            workspace=self.tree.root, provider_bin=self.tree.root, brief=self.tree.root / "brief.md",
            upgraded_install=self.installed, old_daemon_marker=self.tree.root / "old-starts",
            upgraded_daemon_marker=self.tree.root / "new-starts", state=self.state,
            waiter_directory=self.tree.root / "waiters", lease_nonce="e" * 32,
            packaged_sources=(), source_root=self.tree.root)
        receipt = AcceptanceReceipt(self.tree.root / "capacity-receipt.json", 1, 1,
                                    {"pueue": self.target.binaries.pueue, "pueued": self.target.binaries.pueued})
        failure = RuntimeError("capacity terminal daemon fault")
        def select(delegate, _env, arguments, **options):
            pending = lifetime.supervisor_cleanups[0]
            if "predecessor" in pending:
                self.fail("capacity terminal cleanup selected a predecessor entry")
            self.cleanup = pending
            self.assertEqual(delegate, self.target.delegate)
            self.assertEqual(arguments, ["--root", str(self.state), "supervisor", "stop-owner", "--json"])
            self.assertIsNone(options["timeout"])
            self.assertFalse(self.disposal.holds(self.state))
            self.events.append("stop")
            return self.reply
        def daemon_fault(*_args, **_options):
            self.assertTrue(self.disposal.holds(self.state))
            self.assertEqual(lifetime.supervisor_cleanups, [self.cleanup])
            self.events.append("daemon")
            raise failure
        self.stop.side_effect = select
        self.daemon.side_effect = daemon_fault
        with (mock.patch.object(capacity_entry, "pueue_snapshot", return_value={"groups": {"default": {"parallel_tasks": 0}}}),
              mock.patch.object(capacity_entry, "verify_current_installation_upgrade", return_value=([], 1024))):
            with self.assertRaisesRegex(RuntimeError, "capacity terminal daemon fault"):
                capacity_entry.run_capacity_scenario(args=SimpleNamespace(parallel_tasks=1), dispatch_workers=1,
                    lease_nonce="e" * 32, lifetime=lifetime, response_directory=self.tree.root,
                    run_receipt=receipt, fixture=fixture, initial=None)
        original = self.cleanup["owner"]
        output = io.StringIO()
        with mock.patch.object(receipt, "write", wraps=receipt.write) as written, redirect_stdout(output):
            finalization.finalize_fixture(SimpleNamespace(scenario="capacity", output=receipt.output,
                                                         pueue=self.installed / "pueue"),
                                          failure, lifetime, receipt, False)
        self.stop.assert_called_once()
        self.assertEqual(self.daemon.call_count, 2)
        self.assertEqual(output.getvalue().count("private supervisor shutdown remained unverified"), 1)
        self.assertIs(self.cleanup["owner"], original)
        self.assertEqual(lifetime.supervisor_cleanups, [self.cleanup])
        self.assertIs(written.call_args.args[2], failure)
        self.assertEqual(written.call_args.args[1]["pending_supervisor_count"], 1)
        self.assertFalse(self.disposal.holds(self.state))

    def test_root_changed_during_lease_acquisition_refuses_daemon_io(self):
        self.canonical.side_effect = [CLOSURE, CLOSURE, {**CLOSURE, "root_id": "f" * 32}]
        with self.assertRaisesRegex(RuntimeError, "originally selected root"):
            self.shutdown()
        self.stop.assert_called_once()
        self.daemon.assert_not_called()
        self.absence.assert_not_called()
        self.assertNotIn("daemon", self.cleanup)
        self.assertEqual(self.ledger, [self.cleanup])

    def test_missing_selected_delegate_retains_ledger_without_launching_any_control(self):
        pending = dict(self.cleanup)
        del pending["delegate"]
        ledger = [pending]
        with self.assertRaisesRegex(RuntimeError, "selected installed Delegate"):
            invoke_invalid(supervisor.shutdown_pending_private_supervisor, pending, ledger,
                           capture_root=None, disposal=self.disposal)
        self.stop.assert_not_called()
        self.daemon.assert_not_called()
        self.assertEqual(ledger, [pending])


if __name__ == "__main__":
    unittest.main()
