"""Distinguish verified output silence from unrelated failures."""

from pathlib import Path
import json
import tempfile
import unittest
from unittest.mock import patch
import sys

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.private_cli import receipt as private_cli_receipt
from scripts.acceptance.private_cli.stop import scenario as stop_impl
from scripts.acceptance.private_cli import admission as admission_impl
from scripts.acceptance.private_cli import supervisor as supervisor_impl
from scripts.acceptance.private_cli.tests.capture.roots import set_up_private_capture_root
from scripts.acceptance.private_cli.stop.tests.evidence import ROOT
from scripts.acceptance.private_cli.stop.tests.evidence import TASK
from scripts.acceptance.private_cli.stop.tests.evidence import _budget_closure
from scripts.acceptance.private_cli.stop.tests.evidence import _silence_idle_status


class DefaultSilenceFailureEvidenceTests(unittest.TestCase):
    def setUp(self):
        self.capture_root = set_up_private_capture_root(self)
        temporary = tempfile.TemporaryDirectory(prefix="delegate-silence-failure-")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.state = self.root / "state"
        self.lifetime = self.state / "tasks" / TASK / "lifetime"
        self.lifetime.mkdir(parents=True)
        for name in ("intent.json", "worker-wait.json", "terminated.json", "owner.lock"):
            (self.lifetime / name).write_text("PRIVATE_DIAGNOSTIC_CANARY")
        (self.lifetime / "PRIVATE_DIAGNOSTIC_CANARY").touch()
        self.receipt = private_cli_receipt.AcceptanceReceipt(self.root / "receipt.json", 3, 2, {})
        self.tasks = {}
        self.receipt.add_details(default_stop={"tasks": self.tasks})
        self.clock = 0.0

    def invoke_silence(self, statuses, poll_seconds=30):
        task_id = TASK
        closure = _budget_closure(deadline="2026-10-14T00:05:00Z", terminated_at="2026-10-14T00:01:30Z")
        closure["termination"]["cause"] = "output-silence"
        closure["private_output"] = "PRIVATE_DIAGNOSTIC_CANARY"
        response = {"task_id": task_id, "root_id": ROOT, "task_record": "created", "admission": "admitted"}
        specification = {
            "pid": 101, "scope_kind": "process-group", "assurance": "cooperative",
            "owner_sha256": "a" * 64, "registration_sha256": "b" * 64,
            "scope_plan_sha256": "c" * 64, "scope_id_sha256": "d" * 64,
        }
        cohort = self.cohort = _SilenceFailureCohort()
        reads = []

        def status(_delegate, _env, args, **options):
            reads.append(options["receipt"].name)
            self.assertEqual(args[2:], ["status", task_id, "--json"])
            return statuses(len(reads))

        def sleep(_seconds):
            self.clock += poll_seconds

        with patch.object(stop_impl.uuid, "uuid4", return_value=stop_impl.uuid.UUID(hex=task_id)), \
                patch.object(stop_impl, "default_stop_live_lease", return_value=(specification, cohort, {})), \
                patch.object(stop_impl, "await_managed_lifetime_closure", return_value={"tasks": {task_id: closure}}), \
                patch.object(supervisor_impl, "pueue_snapshot", return_value={"tasks": {}}) as raw_queue, \
                patch.object(admission_impl.time, "monotonic", side_effect=lambda: self.clock), \
                patch.object(admission_impl.time, "sleep", side_effect=sleep), \
                patch.object(admission_impl, "run_json", side_effect=status):
            try:
                return stop_impl._prove_default_silence_stop(
                    attempted_task_ids=[], capture_root=self.capture_root, client="client", config="config",
                    delegate="delegate", dispatch_fixture=lambda *_a, **_kw: response, env={}, lease_nonce="n" * 32,
                    receipts=self.root, run_receipt=self.receipt, state=self.state, task_evidence=self.tasks,
                    waiter_directory=self.root / "waiters",
                ), cohort, reads
            finally:
                # The end is observed only through public status: authorized
                # maintenance may already have removed the ended queue row.
                raw_queue.assert_not_called()

    def invoke_timeout(self):
        # Status responses can carry private provider data; none may reach the receipt.
        running = {**_silence_idle_status(TASK, ROOT), "liveness": "running",
                   "error": "provider_failed: PRIVATE_DIAGNOSTIC_CANARY"}
        with self.assertRaises(TimeoutError) as raised:
            self.invoke_silence(lambda _read: running)
        self.assertEqual(str(raised.exception), "created task queue status remained non-ended: " + TASK)
        # A failed observation closes the cohort but retains fixture cleanup custody.
        self.assertTrue(self.cohort.closed)
        self.assertFalse(self.cohort.removed)
        self.receipt.write("FAIL", {"status": "retained"}, raised.exception)
        text = self.receipt.output.read_text()
        self.assertNotIn("PRIVATE_DIAGNOSTIC_CANARY", text)
        recorded = json.loads(text)
        self.assertEqual(recorded["failure"], {
            "code": "default-stop-output-silence-failed", "exception_type": "TimeoutError",
            "phase": "default_stop_output_silence",
        })
        return recorded["default_stop"]["tasks"]["output_silence"]

    def test_reaped_queue_row_still_proves_silence_through_public_status(self):
        running = {**_silence_idle_status(TASK, ROOT), "liveness": "running"}
        ended = _silence_idle_status(TASK, ROOT)
        _, cohort, reads = self.invoke_silence(lambda read: running if read == 1 else ended, poll_seconds=0.2)
        self.assertTrue(cohort.closed)
        self.assertEqual(reads, ["status-default-stop-silence-000.json", "status-default-stop-silence-001.json"])
        evidence = self.tasks["output_silence"]
        self.assertEqual(evidence["queue_ended_observation"], {
            "kind": "published-terminal-observation",
            "final_receipt": "status-default-stop-silence-001.json",
            "poll_receipts": reads,
            "poll_count": 2,
        })
        self.assertEqual(evidence["status"]["status"], "idle_timed_out")
        self.assertEqual(evidence["closure"]["termination"]["cause"], "output-silence")
        self.assertEqual(evidence["fixture_lease_cleanup"], [{"state": "removed"}])

    def test_queue_timeout_keeps_canonical_closure_and_same_poll_without_claiming_success(self):
        evidence = self.invoke_timeout()
        self.assertEqual(evidence["closure"]["termination"], {
            "cause": "output-silence", "scope_empty": True, "observed_at": "2026-10-14T00:01:30Z",
        })
        self.assertEqual(evidence["closure"]["worker_wait"]["exit_code"], 143)
        self.assertEqual(evidence["queue_ended_observation"], {"kind": "pending"})
        self.assertEqual(evidence["diagnostics"], {
            "guardian_identity": "not-recorded",
            "lifetime_entries": {"names": ["intent.json", "owner.lock", "terminated.json", "worker-wait.json"],
                                 "truncated": False, "unrecognized_entry_count": 1},
        })
        self.assertNotIn("status", evidence)
        self.assertNotIn("fixture_lease_cleanup", evidence)

    def test_undocumented_status_fails_without_claiming_silence(self):
        failed = {**_silence_idle_status(TASK, ROOT), "publication": "unknown", "error": "observation failed"}
        with self.assertRaisesRegex(RuntimeError, "operational failure"):
            self.invoke_silence(lambda _read: failed)
        self.assertFalse(self.cohort.removed)
        evidence = self.tasks["output_silence"]
        self.assertEqual(evidence["queue_ended_observation"], {"kind": "pending"})
        self.assertIn("lifetime_entries", evidence["diagnostics"])
        self.assertNotIn("status", evidence)

    def test_capture_failure_keeps_the_original_timeout_and_partial_closure(self):
        with patch.object(stop_impl, "_silence_lifetime_entries", side_effect=PermissionError("PRIVATE_DIAGNOSTIC_CANARY")):
            evidence = self.invoke_timeout()
        self.assertTrue(evidence["closure"]["termination"]["scope_empty"])
        self.assertEqual(evidence["queue_ended_observation"], {"kind": "pending"})
        self.assertEqual(evidence["diagnostics"], {
            "guardian_identity": "not-recorded",
            "capture_errors": [{"stage": "lifetime-entry-names", "exception_type": "PermissionError"}],
        })

    def test_checkpoint_projection_failure_cannot_replace_the_queue_timeout(self):
        with patch.object(stop_impl, "default_stop_closure_evidence", side_effect=ValueError("PRIVATE_DIAGNOSTIC_CANARY")):
            evidence = self.invoke_timeout()
        self.assertNotIn("closure", evidence)
        self.assertEqual(evidence["diagnostics"]["capture_errors"], [
            {"stage": "checkpoint-projection", "exception_type": "ValueError"},
        ])
        self.assertEqual(evidence["queue_ended_observation"], {"kind": "pending"})

    def test_lifetime_name_capture_is_bounded_and_does_not_follow_the_directory(self):
        for sequence in range(1, 70):
            (self.lifetime / f"{sequence:020d}.launch.json").touch()
        evidence = stop_impl._silence_lifetime_entries(self.state, TASK)
        self.assertTrue(evidence["truncated"])
        self.assertLessEqual(len(evidence["names"]), 64)
        self.assertNotIn("PRIVATE_DIAGNOSTIC_CANARY", json.dumps(evidence))
        original = self.lifetime.with_name("original-lifetime")
        self.lifetime.rename(original)
        self.lifetime.symlink_to(original, target_is_directory=True)
        with self.assertRaises(OSError):
            stop_impl._silence_lifetime_entries(self.state, TASK)


class _SilenceFailureCohort:
    def __enter__(self):
        return self

    def __exit__(self, _error_type, _error, _traceback):
        self.closed = True

    def __init__(self):
        self.closed = False
        self.removed = False

    def remove_closed_fifos(self):
        self.removed = True
        return [{"state": "removed"}]


class OutputSilenceStopPolicyTests(unittest.TestCase):
    def fixture(self):
        task_id, root_id = "a" * 32, "b" * 32
        status = {
            "task_id": task_id, "root_id": root_id, "status": "idle_timed_out",
            "last_provider_output_at": "2026-11-09T12:00:00Z",
            "failure": {"code": "task_idle_timed_out", "next_action": "continue_task"},
            "continuation": {"mode": "native", "resumable": True, "predecessor_task_id": task_id},
            "private_output": "must-not-enter-receipt",
        }
        closure = {
            "intent": {"deadline": "2026-11-09T12:05:00Z"},
            "registration": {"scope_kind": "process-group", "assurance": "cooperative"},
            "worker_wait": {"child_pid": 101, "result": "exit-error", "exit_code": 143},
            "launches": [{"pid": 101}],
            "termination": {"cause": "output-silence", "scope_empty": True,
                            "observed_at": "2026-11-09T12:01:30Z"},
        }
        return task_id, root_id, status, closure

    def test_silence_proof_preserves_exact_session_offer_and_no_private_output(self):
        task_id, root_id, status, closure = self.fixture()
        evidence = stop_impl.silence_stop_evidence(status, closure, task_id, root_id)
        self.assertEqual(evidence["status"]["status"], "idle_timed_out")
        self.assertTrue(evidence["status"]["continuation"]["resumable"])
        self.assertEqual(evidence["closure"]["termination"]["cause"], "output-silence")
        self.assertNotIn("must-not-enter-receipt", json.dumps(evidence))

    def test_idle_status_can_retain_the_validated_provider_rejection_error(self):
        task_id, root_id, status, closure = self.fixture()
        status.update(publication="rejected", outcome={"verdict": "rejected"},
                      error="provider_failed: private-rejection-canary")
        evidence = stop_impl.silence_stop_evidence(status, closure, task_id, root_id)
        self.assertEqual(evidence["status"]["status"], "idle_timed_out")
        self.assertNotIn("private-rejection-canary", json.dumps(evidence))

    def test_operational_error_without_a_rejected_outcome_is_not_silence_proof(self):
        task_id, root_id, status, closure = self.fixture()
        status["error"] = "observation failed"
        with self.assertRaises(RuntimeError):
            stop_impl.silence_stop_evidence(status, closure, task_id, root_id)

    def test_wrong_native_cause_or_wall_expiry_cannot_prove_silence(self):
        for cause, observed_at in (("budget", "2026-11-09T12:01:30Z"),
                                   ("output-silence", "2026-11-09T12:05:00Z")):
            with self.subTest(cause=cause, observed_at=observed_at):
                task_id, root_id, status, closure = self.fixture()
                closure["termination"].update(cause=cause, observed_at=observed_at)
                with self.assertRaises(RuntimeError):
                    stop_impl.silence_stop_evidence(status, closure, task_id, root_id)

    def test_missing_or_ineligible_continuation_and_wrong_identity_fail(self):
        for change in ({"resumable": False}, {"predecessor_task_id": "c" * 32}, {"mode": "unsupported"}):
            with self.subTest(change=change):
                task_id, root_id, status, closure = self.fixture()
                status["continuation"].update(change)
                with self.assertRaises(RuntimeError):
                    stop_impl.silence_stop_evidence(status, closure, task_id, root_id)
