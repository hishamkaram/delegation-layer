"""Preserve attempted child ownership across bootstrap and refusal."""

import tempfile
import json
import time
import os
import sys
import unittest
from copy import deepcopy
from pathlib import Path
from unittest.mock import patch, Mock
from types import SimpleNamespace

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.private_cli.fixture.lifetime import FixtureLifetime
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.directories.operations import rollback_owned_directories
from scripts.acceptance.evidence.files import write_json
from scripts.acceptance.private_cli.nested.cleanup import fence_creator
from scripts.acceptance.private_cli.leases.disposal import DisposalLeases
from scripts.acceptance.private_cli.nested.case import NestedCase
from scripts.acceptance.private_cli.receipt import AcceptanceReceipt
from scripts.acceptance.processes.control.contracts import BoundedCommandResult
from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.acceptance.testing.record_fixtures import object_at


class NestedBootstrapCleanupTests(unittest.TestCase):
    """Bootstrap refusal wiring; the native port separately proves store semantics."""

    def setUp(self):
        self.parent = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.owner = DirectoryOwner()
        self.transferred = None
        self.addCleanup(self.close_owned)
        self.base = self.owner.create("bootstrap fixture", self.parent / ".dl-bootstrap", self.parent)
        self.state = self.owner.create("primary state", self.base.directory / "state", self.base.directory)
        captures = self.owner.create("captures", self.base.directory / "captures", self.base.directory)
        workspace = self.owner.create("workspace", self.base.directory / "workspace", self.base.directory)
        self.receipts = self.parent / "receipts"
        self.receipts.mkdir(mode=0o700)
        lifetime = FixtureLifetime(ownership=self.owner, base=self.base.directory, base_token=self.base,
                                   state_token=self.state, capture_token=captures,
                                   private_config=self.state.directory / ".supervisor" / "pueue.yml",
                                   old_install=self.base.directory / "installed",
                                   old_libexec=self.base.directory / "libexec")
        self.receipt = AcceptanceReceipt(self.receipts / "receipt.json", 3, 1, {})
        self.args = SimpleNamespace(nested_topology="other-warm", expected_backend="process-group", nested_cpu_guard=True,
                                    native_fixture=Path(sys.executable))
        fixture = SimpleNamespace(state=self.state.directory, workspace=workspace.directory,
                                  waiter_directory=self.base.directory / "waiters", lease_nonce="fixture-nonce")
        self.case = NestedCase(self.args, lifetime, fixture, self.receipts, self.receipt)
        self.task_id = "c" * 32
        self.calls = []
        self.failure = {"code": "resource_pressure", "stage": "check-resources",
                        "reason_code": "host_cpu_sustained", "next_action": "stop_and_report"}
        self.native_observations = []
        self.native = self.enterContext(patch(
            "scripts.acceptance.private_cli.nested.observation.run_captured_text_command",
            side_effect=self.observe_entry))
        self.enterContext(patch("scripts.acceptance.private_cli.nested.case.NestedCase.command",
                                side_effect=self.command))

    def close_owned(self):
        entries = self.owner.transfer() if self.transferred is None else self.transferred
        rollback_owned_directories(entry for entry in entries if not entry.consumed)

    def root_id(self, state):
        return "a" * 32 if state == self.case.a else "b" * 32

    def initialize(self, state):
        if not (state / "root.json").exists():
            write_json(state / "root.json", {"schema_version": 1, "root_id": self.root_id(state),
                                             "created_at": "2026-11-07T00:00:00Z"})

    def command(self, state, arguments, name, **_options):
        self.calls.append((state, arguments, name))
        if arguments[0] == "dispatch":
            self.initialize(state)
            return {"schema_version": 1, "command": "dispatch", "root_id": self.root_id(state),
                    "task_id": self.task_id, "task_record": "unknown", "admission": "unknown",
                    "failure": self.failure}
        self.assertEqual(arguments, ["supervisor", "stop-owner"])
        return {"root_id": self.root_id(state), "supervisor_owner": {"action": "stop-owner",
                                                                    "state": "not_initialized"}}

    def observe_entry(self, _command, environment, _timeout, *, deadline, capture_root):
        self.assertIs(capture_root, self.case.lifetime.capture_token)
        self.assertLessEqual(deadline, self.case.cleanup_deadline)
        state = Path(environment["DELEGATE_NESTED_FIXTURE_ROOT"])
        token = self.state if state == self.case.a else self.case.b_token
        assert token is not None, "native observation must borrow the original root token"
        # The fake reflects concrete fixture entry changes; native Go tests
        # and the bounded real-port proof own safe rooted-read semantics.
        proof = {"root_id": self.root_id(state), "task_id": self.task_id,
                 "entry_exists": os.path.lexists(state / "tasks" / self.task_id),
                 "root_device": token.identity[0], "root_inode": token.identity[1]}
        self.native_observations.append(proof)
        return SimpleNamespace(returncode=0, stdout="NESTED_TASK_OBSERVATION\t" + json.dumps(proof) + "\n", stderr="")

    def refuse(self, name="warm-a"):
        state = self.case.b if name == "warm-b" else self.case.a
        if name == "warm-b":
            self.initialize(self.case.a)
        elif name == "leader":
            self.prepare_warm_record()
            leader = self.case.configuration["leader"]
            if not isinstance(leader, str):
                self.fail("configured fixture leader must be a task ID")
            self.task_id = leader
        with self.assertRaisesRegex(AcceptanceFailure, "never redispatch") as rejected:
            self.case.dispatch(state, self.task_id, self.parent / "brief.md", "2m", name)
        return state, rejected.exception

    def prepare_warm_record(self):
        self.initialize(self.case.a)
        self.warm_task_id = "d" * 32
        (self.case.a / "tasks").mkdir(mode=0o700, exist_ok=True)
        directory = self.case.a / "tasks" / self.warm_task_id
        directory.mkdir(mode=0o700)
        identity = {"schema_version": 1, "root_id": self.root_id(self.case.a), "task_id": self.warm_task_id}
        # Minimal Python closure projections, not complete prepared-task
        # records. No handoff or lifetime journal claims that a worker launched.
        write_json(directory / "task.json", identity)
        write_json(directory / "meta.json", {**identity, "runner_ownership": "managed"})
        write_json(directory / "outcome.json", {**identity, "verdict": "rejected"})
        self.case.lifetime.attempted_task_ids.append(self.warm_task_id)

    def assert_refusal_cleanup(self, name):
        from scripts.acceptance.private_cli.finalization import finalize_fixture
        state, primary = self.refuse(name)
        raw = self.case.lifetime.attempted_task_ids if state == self.case.a else self.case.b_ids
        attempted = list(raw)
        original = json.loads(json.dumps(self.case.evidence["failed_admission"]))
        self.receipt.add_details(failure_phase="nested_setup")
        with patch("scripts.acceptance.private_cli.nested.cleanup.shutdown_custody_roots",
                   side_effect=lambda observed, _env: (observed,)), \
                patch("scripts.acceptance.private_cli.supervisor.shutdown_custody_roots",
                      side_effect=lambda observed, _env: (observed,)):
            finalize_fixture(SimpleNamespace(scenario="nested-survival", pueue=Path(sys.executable)), primary, self.case.lifetime,
                             self.receipt, False)
        published = json.loads(self.receipt.output.read_text())
        self.assertEqual(published["result"], "FAIL")
        self.assertEqual(published["failure"], {"code": "nested-setup-failed", "exception_type": "AcceptanceFailure",
                                                 "phase": "nested_setup"})
        self.assertEqual(published["nested_survival"]["failed_admission"], original)
        self.assertEqual(original["task_record"], "unknown")
        self.assertEqual(original["failure"], self.failure)
        self.assertEqual(published["nested_survival"]["cleanup"]["status"], "canonical-closure-proven")
        self.assertEqual(published["cleanup"]["status"], "retained")
        self.assertEqual(raw, attempted)
        self.assertTrue(self.base.directory.is_dir())
        self.assertEqual(sum(arguments[0] == "dispatch" for _, arguments, _ in self.calls), 1)
        self.assertTrue(all(arguments[0] != "cancel" for _, arguments, _ in self.calls))
        self.assertIn(state, self.case.lifetime.closed_roots)
        self.assertGreaterEqual(len(self.native_observations), 3)

    def test_warm_a_refusal_closes_without_reclassifying_primary_failure_or_creating_b(self):
        self.assert_refusal_cleanup("warm-a")
        self.assertFalse(self.case.b.exists())

    def completed_cpu_refusal(self, state, arguments, name, **options):
        response = self.command(state, arguments, name, **options)
        if arguments[0] == "dispatch":
            response.update(liveness="undetermined", publication="unknown",
                            resource_admission={"status": "pressure"})
            write_json(self.receipts / (name + ".json"), {
                "exit_code": 1, "failure_class": "nonzero_exit", "response": response,
            })
        return response

    def test_cpu_refusal_snapshot_is_bounded_redacted_and_keeps_primary_cleanup(self):
        listing = b"220 /private/build-canary/go\n100 /private/compile\n4 /private/secret-name\n"
        with patch("scripts.acceptance.private_cli.nested.case.NestedCase.command",
                   side_effect=self.completed_cpu_refusal), \
                patch("scripts.acceptance.private_cli.nested.case.run_bounded_command",
                      return_value=BoundedCommandResult(0, listing)) as snapshot_owner:
            self.assert_refusal_cleanup("warm-a")
        published = json.loads(self.receipt.output.read_text())
        snapshot = published["nested_survival"]["failed_admission"]["host_cpu_snapshot"]
        snapshot_owner.assert_called_once_with(
            ["/bin/ps", "-A", "-o", "pcpu=,comm="], {"LC_ALL": "C"},
            cwd=self.case.fixture.workspace, capture=True, timeout=5, max_output=256 * 1024,
        )
        self.assertEqual(snapshot["status"], "observed")
        self.assertEqual(snapshot["listed_process_count"], {"go": 1, "compile": 1, "other": 1})
        self.assertEqual(snapshot["top_cpu"], [
            {"role": "go", "native_cpu_percent": 220.0},
            {"role": "compile", "native_cpu_percent": 100.0},
            {"role": "other", "native_cpu_percent": 4.0},
        ])
        self.assertFalse(snapshot["admission_intervals_matched"])
        self.assertFalse(snapshot["causal_attribution"])
        self.assertGreaterEqual(snapshot["capture_started_offset_ms"], 0)
        self.assertGreaterEqual(snapshot["capture_completed_offset_ms"], snapshot["capture_started_offset_ms"])
        encoded = json.dumps(snapshot)
        for private in ("build-canary", "secret-name", "/", "argv", "environment", "pid"):
            self.assertNotIn(private, encoded)

    def test_cpu_snapshot_interruption_remains_secondary_to_refusal_and_cleanup(self):
        with patch("scripts.acceptance.private_cli.nested.case.NestedCase.command",
                   side_effect=self.completed_cpu_refusal), \
                patch("scripts.acceptance.private_cli.nested.case.run_bounded_command",
                      side_effect=KeyboardInterrupt("private-canary")) as snapshot_owner:
            self.assert_refusal_cleanup("warm-a")
        snapshot_owner.assert_called_once()
        published = json.loads(self.receipt.output.read_text())
        snapshot = published["nested_survival"]["failed_admission"]["host_cpu_snapshot"]
        self.assertEqual(snapshot["status"], "unavailable")
        self.assertEqual(snapshot["reason"], "capture_unavailable")
        self.assertNotIn("private-canary", json.dumps(published))

    def test_cpu_snapshot_unproven_wait_retains_failure_and_unverified_resource_evidence(self):
        with patch("scripts.acceptance.private_cli.nested.case.NestedCase.command",
                   side_effect=self.completed_cpu_refusal), \
                patch("scripts.acceptance.private_cli.nested.case.run_bounded_command",
                      side_effect=BoundedCommandError(CommandFailure.TERMINATION_TIMEOUT)):
            self.assert_refusal_cleanup("warm-a")
        published = json.loads(self.receipt.output.read_text())
        snapshot = published["nested_survival"]["failed_admission"]["host_cpu_snapshot"]
        self.assertTrue(snapshot["closure_unproven"])
        self.assertEqual(snapshot["status"], "unavailable")
        self.assertEqual(published["result"], "FAIL")
        self.assertEqual(published["cleanup"]["status"], "retained")

    def test_cpu_snapshot_capture_and_projection_faults_are_secondary_evidence(self):
        response = self.completed_cpu_refusal(self.case.a, ["dispatch"], "probe")
        capture = json.loads((self.receipts / "probe.json").read_text())
        cases = (
            (OSError("private-canary"), None, "capture_unavailable"),
            (BoundedCommandError(CommandFailure.TIMEOUT), None, "capture_unavailable"),
            (BoundedCommandError(CommandFailure.TERMINATION_TIMEOUT), None, "capture_unavailable"),
            (SystemExit(9), None, "capture_unavailable"),
            (None, BoundedCommandResult(1, b""), "native_completion_unavailable"),
            (None, BoundedCommandResult(0, b"nan private-canary\n"), "invalid_output"),
            (None, BoundedCommandResult(0, b"\xff"), "invalid_output"),
        )
        for fault, result, reason in cases:
            with self.subTest(fault=type(fault).__name__, reason=reason), \
                    patch("scripts.acceptance.private_cli.nested.case.run_bounded_command",
                          side_effect=fault, return_value=result) as snapshot_owner:
                self.case._record_failed_admission("probe", self.task_id, response, capture=capture)
            snapshot_owner.assert_called_once()
            projected = object_at(self.case.evidence, "failed_admission")
            self.assertEqual(projected["failure"], self.failure)
            snapshot = object_at(projected, "host_cpu_snapshot")
            self.assertEqual(snapshot["status"], "unavailable")
            self.assertEqual(snapshot["reason"], reason)
            self.assertEqual(snapshot.get("closure_unproven", False),
                             isinstance(fault, BoundedCommandError) and fault.reason == CommandFailure.TERMINATION_TIMEOUT)
            self.assertNotIn("private-canary", json.dumps(projected))

    def test_cpu_snapshot_requires_exact_response_and_completed_matching_control(self):
        response = self.completed_cpu_refusal(self.case.a, ["dispatch"], "probe")
        capture = json.loads((self.receipts / "probe.json").read_text())
        for key, value in (("schema_version", True), ("task_id", "d" * 32), ("admission", "admitted"),
                           ("resource_admission", {"status": "unknown"}),
                           ("failure", {**self.failure, "reason_code": "host_memory_critical"})):
            changed = {**response, key: value}
            with self.subTest(key=key), \
                    patch("scripts.acceptance.private_cli.nested.case.run_bounded_command") as snapshot_owner:
                self.case._record_failed_admission("probe", self.task_id, changed, capture=capture)
            snapshot_owner.assert_not_called()
            self.assertNotIn("host_cpu_snapshot", self.case.evidence["failed_admission"])
        for key, value in (("exit_code", True), ("exit_code", 0), ("failure_class", "invocation_error"),
                           ("invocation_error", "private-canary"), ("natural_wait", False),
                           ("response", {**response, "root_id": "d" * 32}),
                           ("response", {**response, "schema_version": True})):
            changed_capture = {**deepcopy(capture), key: value}
            with self.subTest(key=key, value=value), \
                    patch("scripts.acceptance.private_cli.nested.case.run_bounded_command") as snapshot_owner:
                self.case._record_failed_admission("probe", self.task_id, response, capture=changed_capture)
            snapshot_owner.assert_not_called()
            projected = self.case.evidence["failed_admission"]
            self.assertEqual(object_at(projected, "host_cpu_snapshot")["reason"], "control_completion_unavailable")
            self.assertNotIn("private-canary", json.dumps(projected))

    def test_warm_b_refusal_uses_its_immediately_precreated_original_token(self):
        self.assertFalse(self.case.b.exists())
        self.assert_refusal_cleanup("warm-b")
        token = self.case.b_token
        assert token is not None, "warm B must retain its original root token"
        token.assert_live()
        self.assertEqual(token.directory, self.case.b)

    def test_refused_direct_leader_filters_only_itself_and_preserves_warm_history(self):
        state, _primary = self.refuse("leader")
        raw = [self.warm_task_id, self.case.configuration["leader"]]
        self.assertEqual(self.case.lifetime.attempted_task_ids, raw)
        self.case.cleanup_deadline = time.monotonic() + 3
        fence_creator(self.case, self.case.cleanup_deadline)
        self.case.creator_fenced = True
        self.assertEqual(self.case.cleanup_task_ids(state, raw), (self.warm_task_id,))
        self.assertEqual(self.case.lifetime.attempted_task_ids, raw)
        self.assertEqual(len(self.native_observations), 1)
        self.assertEqual(self.native_observations[0], {
            "root_id": self.root_id(state), "task_id": self.case.configuration["leader"],
            "entry_exists": False, "root_device": self.state.identity[0], "root_inode": self.state.identity[1]})

    def test_direct_leader_refusal_closes_without_observing_or_cancelling_absent_leader(self):
        observer = Mock(side_effect=AssertionError("absent leader must not reach public status"))
        with patch("scripts.acceptance.private_cli.nested.cleanup.public_status_observer", return_value=observer):
            self.assert_refusal_cleanup("leader")
        observer.assert_not_called()
        self.assertEqual(self.case.lifetime.attempted_task_ids, [self.warm_task_id, self.case.configuration["leader"]])
        self.assertTrue((self.case.a / "tasks" / self.warm_task_id / "task.json").is_file())

    def test_direct_leader_requires_exact_fenced_unreconciled_childless_attempt(self):
        state, _primary = self.refuse("leader")
        self.case.cleanup_deadline = time.monotonic() + 3
        raw = list(self.case.lifetime.attempted_task_ids)
        failed = dict(object_at(self.case.evidence, "failed_admission"))
        for fault in ("unfenced", "wrong-state", "wrong-configured-leader", "wrong-returned-id", "not-last",
                      "created", "reconciled", "response-key-without-value", "w1-in-b", "w2-in-a"):
            with self.subTest(fault=fault):
                self.case.creator_fenced = fault != "unfenced"
                self.case.lifetime.attempted_task_ids[:] = raw
                self.case.b_ids.clear()
                self.case.responses.clear()
                self.case.evidence["failed_admission"] = dict(failed)
                leader = self.case.configuration["leader"]
                selected = state
                if fault == "wrong-state":
                    selected = self.case.b
                elif fault == "wrong-configured-leader":
                    self.case.configuration["leader"] = "e" * 32
                elif fault == "wrong-returned-id":
                    self.case.evidence["failed_admission"]["task_id"] = "e" * 32
                elif fault == "not-last":
                    self.case.lifetime.attempted_task_ids.append("e" * 32)
                elif fault == "created":
                    self.case.evidence["failed_admission"]["task_record"] = "created"
                elif fault in {"reconciled", "response-key-without-value"}:
                    self.case.responses["leader"] = {"task_id": leader} if fault == "reconciled" else None
                elif fault == "w1-in-b":
                    self.case.b_ids.append(self.case.configuration["w1"])
                elif fault == "w2-in-a":
                    self.case.lifetime.attempted_task_ids.insert(0, self.case.configuration["w2"])
                try:
                    requested = tuple(self.case.lifetime.attempted_task_ids)
                    self.assertEqual(self.case.cleanup_task_ids(selected, requested), requested)
                    self.native.assert_not_called()
                finally:
                    self.case.configuration["leader"] = leader

    def test_direct_leader_reappearance_blocks_actual_removal_even_with_filtered_input(self):
        from scripts.acceptance.private_cli.root_cleanup import remove_private_acceptance_root
        state, _primary = self.refuse("leader")
        self.case.cleanup_deadline = time.monotonic() + 3
        fence_creator(self.case, self.case.cleanup_deadline)
        self.case.creator_fenced = True
        self.assertEqual(self.case.cleanup_task_ids(state, self.case.lifetime.attempted_task_ids), (self.warm_task_id,))
        self.assertEqual(self.case.read_closure(state, ())["tasks"], {})
        (state / "tasks" / self.task_id).mkdir(mode=0o700)
        self.transferred = self.owner.transfer()
        with DisposalLeases() as disposal, self.assertRaisesRegex(AcceptanceFailure, "entry is present"):
            remove_private_acceptance_root(self.base, self.transferred,
                                           managed_state_roots=((state, ()),), disposal=disposal,
                                           deadline=self.case.cleanup_deadline, reader=self.case.read_closure)
        self.assertTrue(self.base.directory.is_dir())
        self.assertEqual(self.case.lifetime.attempted_task_ids, [self.warm_task_id, self.task_id])
        self.assertTrue(self.native_observations[-1]["entry_exists"])

    def test_cold_root_remains_absent_after_primary_bootstrap_refusal(self):
        self.base = self.owner.create("cold fixture", self.parent / ".dl-cold", self.parent)
        self.state = self.owner.create("cold primary state", self.base.directory / "state", self.base.directory)
        captures = self.owner.create("cold captures", self.base.directory / "captures", self.base.directory)
        lifetime = FixtureLifetime(ownership=self.owner, base=self.base.directory, base_token=self.base,
                                   state_token=self.state, capture_token=captures,
                                   private_config=self.state.directory / ".supervisor" / "pueue.yml",
                                   old_install=self.base.directory / "installed",
                                   old_libexec=self.base.directory / "libexec")
        args = SimpleNamespace(nested_topology="other-cold", expected_backend="process-group", nested_cpu_guard=True,
                               native_fixture=Path(sys.executable))
        fixture = SimpleNamespace(state=self.state.directory, workspace=self.parent,
                                  waiter_directory=self.base.directory / "waiters", lease_nonce="cold-nonce")
        self.case = NestedCase(args, lifetime, fixture, self.receipts, self.receipt)
        self.assertFalse(self.case.b.exists())
        self.assert_refusal_cleanup("warm-a")
        self.assertFalse(self.case.b.exists())
        self.assertIsNone(self.case.b_token)

    def test_already_filtered_ids_reprove_raw_candidate_and_reappearance_retains(self):
        state, _primary = self.refuse()
        self.case.cleanup_deadline = time.monotonic() + 3
        fence_creator(self.case, self.case.cleanup_deadline)
        self.case.creator_fenced = True
        self.assertEqual(self.case.cleanup_task_ids(state, [self.task_id]), ())
        self.assertEqual(self.case.read_closure(state, ())["tasks"], {})
        (state / "tasks").mkdir(mode=0o700)
        (state / "tasks" / self.task_id).mkdir(mode=0o700)
        with self.assertRaisesRegex(AcceptanceFailure, "entry is present"):
            self.case.read_closure(state, ())
        self.assertEqual(len(self.native_observations), 3)
        self.assertTrue(self.base.directory.is_dir())

    def test_finalizer_raw_attempts_are_filtered_at_closure_reader(self):
        state, _primary = self.refuse()
        self.case.cleanup_deadline = time.monotonic() + 3
        fence_creator(self.case, self.case.cleanup_deadline)
        self.case.creator_fenced = True
        self.assertEqual(self.case.read_closure(state, self.case.lifetime.attempted_task_ids)["tasks"], {})
        self.assertEqual(self.case.lifetime.attempted_task_ids, [self.task_id])
        self.assertEqual(len(self.native_observations), 1)

    def test_root_removal_rechecks_raw_refused_id_after_filtered_read(self):
        from scripts.acceptance.private_cli.root_cleanup import remove_private_acceptance_root
        state, _primary = self.refuse()
        self.case.cleanup_deadline = time.monotonic() + 3
        fence_creator(self.case, self.case.cleanup_deadline)
        self.case.creator_fenced = True
        self.assertEqual(self.case.cleanup_task_ids(state, [self.task_id]), ())
        self.assertEqual(self.case.read_closure(state, ())["tasks"], {})
        (state / "tasks").mkdir(mode=0o700)
        (state / "tasks" / self.task_id).mkdir(mode=0o700)
        self.transferred = self.owner.transfer()
        with DisposalLeases() as disposal, self.assertRaisesRegex(AcceptanceFailure, "entry is present"):
            remove_private_acceptance_root(self.base, self.transferred,
                                           managed_state_roots=((state, ()),), disposal=disposal,
                                           deadline=self.case.cleanup_deadline, reader=self.case.read_closure)
        self.assertTrue(self.base.directory.is_dir())
        self.assertEqual(self.case.lifetime.attempted_task_ids, [self.task_id])
        self.assertTrue(self.native_observations[-1]["entry_exists"])

    def test_expired_read_and_native_fault_or_changed_pin_cannot_exclude_attempt(self):
        state, _primary = self.refuse()
        self.case.creator_fenced = True
        self.case.cleanup_deadline = time.monotonic() - 1
        with self.assertRaisesRegex(AcceptanceFailure, "deadline expired"):
            self.case.cleanup_task_ids(state, [self.task_id])
        self.native.assert_not_called()
        self.case.cleanup_deadline = time.monotonic() + 3
        for fault in (SimpleNamespace(returncode=1, stdout="", stderr="read/close fault"),
                      SimpleNamespace(returncode=0, stdout="NESTED_TASK_OBSERVATION\t" + json.dumps({
                          "root_id": self.root_id(state), "task_id": self.task_id, "entry_exists": False,
                          "root_device": self.state.identity[0], "root_inode": self.state.identity[1] + 1}), stderr="")):
            with self.subTest(fault=fault), patch(
                    "scripts.acceptance.private_cli.nested.observation.run_captured_text_command",
                    return_value=fault), self.assertRaises(AcceptanceFailure):
                self.case.cleanup_task_ids(state, [self.task_id])
        self.assertEqual(self.case.lifetime.attempted_task_ids, [self.task_id])

    def test_replaced_original_root_is_rejected_before_native_observation(self):
        state, _primary = self.refuse()
        self.case.creator_fenced = True
        self.case.cleanup_deadline = time.monotonic() + 3
        retained = state.with_name("original-state")
        state.rename(retained)
        state.mkdir(mode=0o700)
        try:
            with self.assertRaisesRegex(RuntimeError, "replaced"):
                self.case.cleanup_task_ids(state, [self.task_id])
            self.native.assert_not_called()
        finally:
            state.rmdir()
            retained.rename(state)

    def test_unfenced_leader_attempted_or_exception_path_remains_strict(self):
        from scripts.acceptance.private_cli.nested.cleanup import cancel_owned_setup
        state, _primary = self.refuse()
        self.case.cleanup_deadline = time.monotonic() + 3
        with self.assertRaisesRegex(AcceptanceFailure, "owned setup task is not a regular record"):
            cancel_owned_setup(self.case, state, [self.task_id], self.case.cleanup_deadline)
        self.case.creator_fenced = True
        self.case.lifetime.attempted_task_ids.append(self.case.configuration["leader"])
        with self.assertRaisesRegex(AcceptanceFailure, "owned setup task is not a regular record"):
            cancel_owned_setup(self.case, state, [self.task_id], self.case.cleanup_deadline)
        self.case.lifetime.attempted_task_ids.pop()
        del self.case.evidence["failed_admission"]
        self.case.lifetime.attempted_task_ids.clear()
        with patch.object(NestedCase, "command", side_effect=TimeoutError("bootstrap control unresolved")), \
                self.assertRaisesRegex(TimeoutError, "control unresolved"):
            self.case.dispatch(state, self.task_id, self.parent / "brief.md", "2m", "warm-a")
        with self.assertRaisesRegex(AcceptanceFailure, "owned setup task is not a regular record"):
            cancel_owned_setup(self.case, state, [self.task_id], self.case.cleanup_deadline)
        self.native.assert_not_called()

    def test_created_setup_missing_its_record_never_uses_absence_exception(self):
        from scripts.acceptance.private_cli.nested.cleanup import cancel_owned_setup
        state, _primary = self.refuse()
        self.case.creator_fenced = True
        self.case.cleanup_deadline = time.monotonic() + 3
        object_at(self.case.evidence, "failed_admission")["task_record"] = "created"
        with self.assertRaisesRegex(AcceptanceFailure, "owned setup task is not a regular record"):
            cancel_owned_setup(self.case, state, [self.task_id], self.case.cleanup_deadline)
        self.native.assert_not_called()
