"""A native cancellation PASS is exact-stop/closure proof, never a successful task result."""

from copy import deepcopy
import hashlib
import json
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native import cancellation, cli
from scripts.acceptance.native.selection import _scenario
from scripts.acceptance.native import dispatch
from scripts.acceptance.native import operations as native_operations
from scripts.acceptance.native.constants import WATCH_SECONDS, cancellation_budget
from scripts.acceptance.native.tests.support import lifetime_closure_source
from scripts.acceptance.native_evidence.lifetime_closure import lifetime_closure_error
from scripts.acceptance.testing.record_fixtures import object_at


ROOT, TASK, REQUEST = "a" * 32, "b" * 32, "c" * 32


class CancellationControlTests(unittest.TestCase):
    def request(self):
        return {"root_id": ROOT, "task_id": TASK, "stop": {"request_id": REQUEST,
                "cause": "user", "requested": True, "attempted": True, "in_flight": True}}

    def status(self, terminated=True):
        return {"root_id": ROOT, "task_id": TASK, "publication": "unknown",
                "stops": [{"request_id": REQUEST, "cause": "user", "requested": True,
                           "terminated": terminated}]}

    def failure_owner(self, directory: Path, primary: BaseException):
        captures = directory / "cancel-control"
        captures.mkdir()
        (captures / "stdout").write_text(json.dumps(self.request()))
        return SimpleNamespace(args=SimpleNamespace(cancel_budget="unlimited"), scenario="cancel-output",
            briefs=directory, output=directory, root_id=ROOT, tasks={"cancel": TASK},
            timeout_state=SimpleNamespace(write_cancel_brief=Mock(return_value=directory / "brief"),
                                          liveness={"ready": True}),
            launch_environment=Mock(return_value={}), dispatch=Mock(return_value=TASK),
            record_timeout_liveness=Mock(), _request_binding=Mock(side_effect=primary),
            task_command_prefix=lambda: ["delegate", "--root", "owned-root"],
            direct=Mock(return_value=SimpleNamespace(directory=captures)),
            ops=SimpleNamespace(status=Mock(return_value=dict(self.status(), liveness="ended"))),
            wait_timeout_leases_closed=Mock(), _sync_ops_owned_tasks=Mock())

    def test_auxiliary_dispatch_receipt_failure_syncs_only_positive_admission_before_stopping(self):
        for error_type in (OSError, KeyboardInterrupt):
            with self.subTest(error_type=error_type), tempfile.TemporaryDirectory(prefix="native-cancel-admission-sync-") as temporary:
                primary = error_type("auxiliary dispatch receipt failed after positive admission")
                owner = self.failure_owner(Path(temporary), primary)
                owner.root_id, owner.tasks, owner.numeric_ids = None, {}, {}
                owner.ops.root_id, owner.ops.tasks = ROOT, {"cancel": TASK}
                owner.ops.numbers, owner.ops.labels = {"cancel": 7}, {"cancel": f"delegate:{ROOT}:{TASK}"}
                owner.ops.dispatch_attempts = {TASK}
                owner._sync_ops_owned_tasks = lambda: native_operations._sync_ops_owned_tasks(owner)
                owner.dispatch.side_effect = primary
                owner.timeout_state.liveness = None
                with self.assertRaises(error_type) as caught:
                    cancellation.run(owner)
                self.assertIs(caught.exception, primary)
                self.assertEqual((owner.root_id, owner.tasks, owner.numeric_ids),
                                 (ROOT, {"cancel": TASK}, {TASK: 7}))
                owner.direct.assert_called_once()
                self.assertEqual(owner.direct.call_args.args[1][-3:], ["cancel", TASK, "--json"])

    def test_unknown_or_not_created_dispatch_never_acquires_a_cleanup_task(self):
        for admitted, attempted in ((False, False), (True, False)):
            with self.subTest(admitted=admitted), tempfile.TemporaryDirectory(prefix="native-cancel-unknown-admission-") as temporary:
                primary = OSError("dispatch failed without positive ownership")
                owner = self.failure_owner(Path(temporary), primary)
                owner.root_id, owner.tasks, owner.numeric_ids = None, {}, {}
                owner.ops.root_id = ROOT
                owner.ops.tasks = {"cancel": TASK} if admitted else {}
                owner.ops.numbers, owner.ops.labels = {"cancel": 7}, {"cancel": f"delegate:{ROOT}:{TASK}"}
                owner.ops.dispatch_attempts = {TASK} if attempted else set()
                owner._sync_ops_owned_tasks = lambda: native_operations._sync_ops_owned_tasks(owner)
                owner.dispatch.side_effect = primary
                with self.assertRaises(OSError) as caught:
                    cancellation.run(owner)
                self.assertIs(caught.exception, primary)
                self.assertEqual(owner.tasks, {})
                owner.direct.assert_not_called()

    def test_admission_sync_failure_preserves_original_exception_and_reports_unresolved_cleanup(self):
        with tempfile.TemporaryDirectory(prefix="native-cancel-sync-fault-") as temporary:
            primary = OSError("original dispatch fault")
            owner = self.failure_owner(Path(temporary), primary)
            owner.dispatch.side_effect = primary
            owner._sync_ops_owned_tasks.side_effect = RuntimeError("identity conflict")
            with self.assertRaises(OSError) as caught:
                cancellation.run(owner)
            self.assertIs(caught.exception, primary)
            owner.direct.assert_not_called()
            observation = json.loads((owner.output / "cancel-failure-stop.json").read_bytes())
            self.assertEqual((observation["status"], observation["stage"]), ("unresolved", "admission-sync"))

    def test_pre_cancel_assertion_failure_stops_only_its_admitted_unlimited_task(self):
        with tempfile.TemporaryDirectory(prefix="native-cancel-unwind-") as temporary:
            primary = AcceptanceFailure("injected binding failure before public cancel")
            owner = self.failure_owner(Path(temporary), primary)
            with self.assertRaises(AcceptanceFailure) as caught:
                cancellation.run(owner)
            self.assertIs(caught.exception, primary)
            owner.direct.assert_called_once()
            self.assertEqual(owner.direct.call_args.args[1][-3:], ["cancel", TASK, "--json"])
            owner.wait_timeout_leases_closed.assert_called_once()
            self.assertFalse(hasattr(owner, "success_receipt"))

    def test_failure_after_primary_cancel_never_replays_and_success_adds_no_cleanup_stop(self):
        for success in (False, True):
            with self.subTest(success=success), tempfile.TemporaryDirectory(prefix="native-cancel-single-request-") as temporary:
                primary = AcceptanceFailure("injected after primary cancel")
                owner = self.failure_owner(Path(temporary), primary)

                def body(acceptance, attempt):
                    cancellation._send_cancel(acceptance, TASK, attempt, "cancel-request")
                    if success:
                        return 0
                    raise primary

                with patch.object(cancellation, "_run", side_effect=body):
                    if success:
                        self.assertEqual(cancellation.run(owner), 0)
                        owner.ops.status.assert_not_called()
                    else:
                        with self.assertRaises(AcceptanceFailure) as caught:
                            cancellation.run(owner)
                        self.assertIs(caught.exception, primary)
                owner.direct.assert_called_once()

    def test_cleanup_fault_preserves_original_failure_and_reports_exact_unresolved_resource(self):
        with tempfile.TemporaryDirectory(prefix="native-cancel-cleanup-fault-") as temporary:
            primary = AcceptanceFailure("original assertion")
            owner = self.failure_owner(Path(temporary), primary)
            owner.direct.side_effect = OSError("private control transport failed")
            owner.ops.status.return_value = dict(self.status(False), liveness="running")
            with self.assertRaises(AcceptanceFailure) as caught:
                cancellation.run(owner)
            self.assertIs(caught.exception, primary)
            owner.direct.assert_called_once()
            owner.wait_timeout_leases_closed.assert_not_called()
            observation = json.loads((owner.output / "cancel-failure-stop.json").read_bytes())
            self.assertEqual((observation["root_id"], observation["task_id"], observation["status"]),
                             (ROOT, TASK, "unresolved"))
            self.assertTrue(observation["no_replay"])
            self.assertTrue(any("cleanup is unresolved" in note for note in primary.__notes__))

    def test_lost_cancel_reply_is_not_replayed_when_exact_task_has_already_ended(self):
        with tempfile.TemporaryDirectory(prefix="native-cancel-lost-reply-") as temporary:
            primary = AcceptanceFailure("original assertion")
            owner = self.failure_owner(Path(temporary), primary)
            owner.direct.side_effect = OSError("lost cancel response")
            with self.assertRaises(AcceptanceFailure) as caught:
                cancellation.run(owner)
            self.assertIs(caught.exception, primary)
            owner.direct.assert_called_once()
            observation = json.loads((owner.output / "cancel-failure-stop.json").read_bytes())
            self.assertEqual(observation["status"], "task-ended-observed")
            self.assertEqual(observation["control_error_type"], "OSError")
            self.assertIsNone(observation["request_id"])

    def collected_interruption(self):
        # internal/app/task_observation.go:130 and task_observation_projection.go:54.
        return {"schema_version": 1, "command": "collect", "root_id": ROOT, "task_id": TASK,
            "status": "interrupted", "publication": "unknown",
            "continuation": {"resumable": False, "mode": "native", "predecessor_task_id": TASK,
                             "reason": "task was cancelled by the user", "session_source": "observed"},
            "failure": {"code": "task_interrupted", "stage": "collect", "next_action": "stop_and_report"},
            "error": "task was interrupted before it published an outcome"}

    def test_terminal_cancelled_collect_reply_is_valid_but_other_exit_one_replies_are_not(self):
        valid = self.collected_interruption()
        cancellation.validate_collection(valid, ROOT, TASK, exit_code=1)
        mutations = (
            {"root_id": "d" * 32}, {"task_id": "d" * 32}, {"command": "status"}, {"schema_version": True},
            {"publication": "committed"}, {"outcome": {"verdict": "committed"}}, {"payload": {"text": "success"}},
            {"error": "collection storage failed"}, {"status": "running"}, {"publication": "rejected"},
            {"failure": {"code": "operational_failure", "stage": "collect", "next_action": "stop_and_report"}},
            {"failure": {"code": "task_interrupted", "stage": "collect", "next_action": "continue_task"}},
            {"continuation": dict(valid["continuation"], resumable=True)},
            {"continuation": dict(valid["continuation"], continue_command="delegate continue task")},
            {"continuation": dict(valid["continuation"], predecessor_task_id="d" * 32)},
            {"continuation": dict(valid["continuation"], reason="native process disappeared")},
            {"status": "timed_out", "failure": {"code": "task_cancelled", "stage": "collect",
                                                "next_action": "stop_and_report"},
             "pending": {"kind": "publication"}, "error": ""},
        )
        for mutation in mutations:
            with self.subTest(mutation=mutation), self.assertRaises(AcceptanceFailure):
                cancellation.validate_collection(dict(valid, **mutation), ROOT, TASK, exit_code=1)

    def test_rejected_collection_requires_clean_rejected_publication_and_keeps_outcome_validation(self):
        rejected = {"schema_version": 1, "command": "collect", "root_id": ROOT, "task_id": TASK,
                    "publication": "rejected", "outcome": {"verdict": "rejected"}}
        cancellation.validate_collection(rejected, ROOT, TASK, exit_code=4)
        # Content, immutable binding and seal proof remain verify_collected_outcome's job.
        for mutation in ({"publication": "unknown"}, {"error": "outcome release failed"},
                         {"outcome": {"verdict": "committed"}}):
            with self.subTest(mutation=mutation), self.assertRaises(AcceptanceFailure):
                cancellation.validate_collection(dict(rejected, **mutation), ROOT, TASK, exit_code=4)

    def test_driver_accepts_the_terminal_exit_one_wire_and_keeps_captured_output_unsealed(self):
        with tempfile.TemporaryDirectory(prefix="native-cancel-terminal-wire-") as temporary:
            root = Path(temporary)
            owner = self.failure_owner(root, AcceptanceFailure("unused fault"))
            owner.provider, owner.mode = "codex:exec", "workspace-write"
            taskdir = root / "task"
            (taskdir / "raw").mkdir(parents=True)
            for filename in ("task.json", "meta.json", "brief.md"):
                (taskdir / filename).write_text("immutable request input")
            (taskdir / "raw/stdout").write_bytes(b"captured provider prefix\n")
            owner._request_binding = Mock(return_value=(taskdir, {}, {}, None, None, None))
            owner._validate_task_selection, owner._validate_task_policy = Mock(), Mock(return_value={})
            owner.session_ref = lambda _task: "recorded-native-session"
            owner.wait_done = Mock(return_value={"status": {"Done": {"result": {"Failed": 1}}}})
            owner.ops.expect_terminal_result = Mock()

            collected_capture = root / "collect-control"
            collected_capture.mkdir()
            (collected_capture / "stdout").write_text(json.dumps(self.collected_interruption()))
            cancel_control = owner.direct.return_value
            owner.direct.side_effect = lambda name, *_args, **_kwargs: (
                SimpleNamespace(directory=collected_capture, result={"exit_code": 1, "natural_wait": True})
                if name == "cancel-collect" else cancel_control)
            owner.shutdown = Mock()
            owner.model_discovery_summary = None
            owner.native_mode_receipt = owner.provider_runtime_receipt = owner.lifecycle_receipt = lambda: {}
            self.assertEqual(cancellation.run(owner), 0)
            self.assertEqual(owner.direct.call_count, 2)
            self.assertEqual(owner.direct.call_args.args[1][-5:], ["collect", TASK, "--watch", "0s", "--json"])
            self.assertEqual(owner.direct.call_args.kwargs["expected"], {1, 4})
            owner.shutdown.assert_called_once()
            self.assertFalse(owner.success_receipt["captured_output"]["sealed"])
            self.assertFalse((taskdir / "provider.exit").exists())

    def rejected_diagnostic(self):
        diagnostic = {"code": "provider_failed", "message": "Codex reported a failed or interrupted turn."}
        return {"schema_version": 1, "command": "collect", "root_id": ROOT, "task_id": TASK,
            "publication": "rejected", "liveness": "undetermined",
            "outcome": {"verdict": "rejected", "diagnostics": [diagnostic]},
            "diagnostics": [dict(diagnostic)],
            "error": "provider_failed: Codex reported a failed or interrupted turn."}

    def test_terminal_rejection_without_stop_projection_fails_promptly_without_claiming_causality(self):
        owner = SimpleNamespace(root_id=ROOT, ops=SimpleNamespace(status=Mock(return_value=self.rejected_diagnostic())))
        clock = [0.0]
        sleep = Mock(side_effect=lambda delay: clock.__setitem__(0, clock[0] + delay))
        with self.assertRaisesRegex(AcceptanceFailure, "terminal rejected outcome"):
            cancellation.wait_requested_stop(owner, TASK, REQUEST, timeout=2,
                monotonic_fn=lambda: clock[0], sleep_fn=sleep)
        owner.ops.status.assert_called_once()
        sleep.assert_not_called()
        self.assertFalse(cancellation.stopped_by_request(self.rejected_diagnostic(), ROOT, TASK, REQUEST))

    def test_failure_unwind_delegates_terminal_outcome_scope_proof_without_rewaiting_or_ended_claim(self):
        with tempfile.TemporaryDirectory(prefix="native-cancel-terminal-unwind-") as temporary:
            primary = AcceptanceFailure("requested stop causality remains unverified")
            owner = self.failure_owner(Path(temporary), primary)
            owner.ops.status.return_value = self.rejected_diagnostic()
            with patch.object(cancellation, "wait_requested_stop", side_effect=AssertionError("must not rewait")) as wait:
                with self.assertRaises(AcceptanceFailure) as caught:
                    cancellation.run(owner)
            self.assertIs(caught.exception, primary)
            wait.assert_not_called()
            owner.direct.assert_called_once()
            owner.wait_timeout_leases_closed.assert_not_called()
            observation = json.loads((owner.output / "cancel-failure-stop.json").read_bytes())
            self.assertEqual(observation["status"], "terminal-outcome-observed")
            self.assertEqual(observation["canonical_closure"], "existing failure finalizer must still verify closure")
            self.assertFalse(hasattr(owner, "success_receipt"))

    def test_rejected_collection_accepts_only_the_exact_normal_diagnostic_projection(self):
        valid = self.rejected_diagnostic()
        cancellation.validate_collection(valid, ROOT, TASK, exit_code=4)
        normal_failure = {"code": "provider_output_rejected", "stage": "collect", "next_action": "stop_and_report"}
        cancellation.validate_collection(dict(valid, failure=normal_failure), ROOT, TASK, exit_code=4)
        for mutation in ({"error": "outcome release failed"}, {"error": ""},
                         {"root_id": "d" * 32}, {"task_id": "d" * 32}, {"publication": "committed"},
                         {"outcome": {"verdict": "committed"}}, {"diagnostics": []},
                         {"failure": dict(normal_failure, code="operational_failure")},
                         {"failure": dict(normal_failure, stage="status")},
                         {"failure": dict(normal_failure, next_action="continue_task")}):
            with self.subTest(mutation=mutation), self.assertRaises(AcceptanceFailure):
                cancellation.validate_collection(dict(valid, **mutation), ROOT, TASK, exit_code=4)
        for exit_code in (0, 1, 3, True):
            with self.subTest(exit_code=exit_code), self.assertRaises(AcceptanceFailure):
                cancellation.validate_collection(valid, ROOT, TASK, exit_code=exit_code)
        with self.assertRaises(AcceptanceFailure):
            cancellation.validate_collection(self.collected_interruption(), ROOT, TASK, exit_code=4)

    def test_collection_uses_the_owned_control_exit_not_just_a_diagnostic_json_reply(self):
        with tempfile.TemporaryDirectory(prefix="native-cancel-collect-exit-") as temporary:
            root = Path(temporary)
            captured = root / "capture"
            captured.mkdir()
            (captured / "stdout").write_text(json.dumps(self.rejected_diagnostic()))
            process = SimpleNamespace(directory=captured, result={"natural_wait": True, "exit_code": 4})
            owner = SimpleNamespace(root_id=ROOT, output=root, direct=Mock(return_value=process),
                                    task_command_prefix=lambda: ["delegate", "--root", "owned-root"])
            for metadata in ({"natural_wait": True, "exit_code": 1},
                             {"natural_wait": False, "exit_code": 4},
                             {"natural_wait": True, "exit_code": True}, None):
                process.result = metadata
                with self.subTest(metadata=metadata), self.assertRaises(AcceptanceFailure):
                    cancellation.collect_cancelled(owner, TASK)
                # Every test retains its existing process capture and no native task is launched.
                receipt = root / "cancel-collect.json"
                if receipt.exists():
                    receipt.unlink()
            process.result = {"natural_wait": True, "exit_code": 4}
            self.assertEqual(cancellation.collect_cancelled(owner, TASK), self.rejected_diagnostic())

    def test_failure_unwind_also_delegates_when_rejection_settles_during_its_observation(self):
        with tempfile.TemporaryDirectory(prefix="native-cancel-terminal-transition-") as temporary:
            primary = AcceptanceFailure("original cancellation assertion")
            owner = self.failure_owner(Path(temporary), primary)
            owner.ops.status.side_effect = [dict(self.status(False), liveness="running"), self.rejected_diagnostic()]
            with self.assertRaises(AcceptanceFailure) as caught:
                cancellation.run(owner)
            self.assertIs(caught.exception, primary)
            self.assertEqual(owner.ops.status.call_count, 2)
            owner.direct.assert_called_once()
            owner.wait_timeout_leases_closed.assert_not_called()
            observation = json.loads((owner.output / "cancel-failure-stop.json").read_bytes())
            self.assertEqual(observation["status"], "terminal-outcome-observed")
            self.assertFalse(hasattr(owner, "success_receipt"))

    def test_exact_live_user_stop_is_required(self):
        self.assertEqual(cancellation.requested_stop(self.request(), ROOT, TASK), REQUEST)
        for field, value in (("cause", "budget"), ("attempted", False), ("in_flight", False),
                             ("request_id", "bad")):
            request = self.request()
            request["stop"][field] = value
            with self.subTest(field=field), self.assertRaises(AcceptanceFailure):
                cancellation.requested_stop(request, ROOT, TASK)

    def test_acknowledgement_unrelated_stop_and_false_completion_are_not_closure(self):
        self.assertFalse(cancellation.stopped_by_request(self.status(False), ROOT, TASK, REQUEST))
        self.assertFalse(cancellation.stopped_by_request(self.status(), ROOT, TASK, "d" * 32))
        self.assertTrue(cancellation.stopped_by_request(self.status(), ROOT, TASK, REQUEST))
        for status in (dict(self.status(), publication="committed"),
                       dict(self.status(), outcome={"verdict": "committed"}),
                       dict(self.status(), task_id="d" * 32)):
            with self.subTest(status=status), self.assertRaises(AcceptanceFailure):
                cancellation.stopped_by_request(status, ROOT, TASK, REQUEST)

    def test_cancelled_rejected_outcome_still_observes_completed_user_stop(self):
        status = dict(self.status(), publication="rejected", outcome={"verdict": "rejected"},
                      failure={"code": "task_interrupted", "next_action": "stop_and_report"})
        self.assertTrue(cancellation.stopped_by_request(status, ROOT, TASK, REQUEST))

    def test_unlimited_task_keeps_an_explicit_finite_outer_observation(self):
        budget = cancellation_budget("unlimited")
        self.assertEqual((budget.requested, budget.canonical, budget.nanos), ("unlimited", "unlimited", 0))
        self.assertEqual(budget.watch_seconds, WATCH_SECONDS)
        clock = [0.0]
        owner = SimpleNamespace(root_id=ROOT, ops=SimpleNamespace(status=lambda *_args, **_kw: self.status(False)))
        with self.assertRaisesRegex(AcceptanceFailure, "finite bound"):
            cancellation.wait_requested_stop(owner, TASK, REQUEST, timeout=2,
                monotonic_fn=lambda: clock[0], sleep_fn=lambda delay: clock.__setitem__(0, clock[0] + delay))
        with self.assertRaises(ValueError):
            cancellation_budget(None)

    def test_cancellation_selection_is_explicit_and_outside_positive_modes(self):
        for scenario, mode in (("cancel-output", "workspace-write"), ("cancel-question", "read-only")):
            for provider in ("claude:print", "codex:exec"):
                self.assertEqual(_scenario(provider, mode, scenario), scenario)
                args = cli.build_parser().parse_args(["--provider", provider, "--permission", mode,
                    "--scenario", scenario, "--cancel-budget", "unlimited"])
                self.assertEqual(cli._budget_fields(args)["canonical_task_budget"], "unlimited")
        with self.assertRaises(AcceptanceFailure):
            _scenario("pi:json", "workspace-write", "cancel-output")

    def test_completed_prose_cannot_stand_in_for_a_pending_native_question(self):
        owner = SimpleNamespace(_interaction_observer=SimpleNamespace(next_name=lambda: "pending"),
            _interaction_events=Mock(return_value={"interaction": {"closed": True, "pending_requests": []},
                                                   "events": [], "cursor": 1}))
        with self.assertRaisesRegex(AcceptanceFailure, "without the required pending question"):
            dispatch.wait_for_interaction(owner, TASK, pending=True)
        owner._interaction_events.assert_called_once()

    def test_requested_closure_is_exact_scoped_and_never_weakens_positive_default(self):
        proof = lifetime_closure_source({"cancel": TASK})
        fact = object_at(proof, "ordinary", "tasks", TASK)
        fact["cause"] = "requested"
        self.assertEqual(lifetime_closure_error(proof, task_ids=[TASK]), "lifetime_closure_unproven")
        self.assertIsNone(lifetime_closure_error(proof, task_ids=[TASK], requested_task_ids=[TASK]))
        for mutation in ({"cause": "completed"}, {"cause": "budget"}, {"scope_empty": False},
                         {"recovered": True}, {"wait_result": "absent"}):
            bad = deepcopy(proof)
            object_at(bad, "ordinary", "tasks", TASK).update(mutation)
            with self.subTest(mutation=mutation):
                self.assertIsNotNone(lifetime_closure_error(bad, task_ids=[TASK], requested_task_ids=[TASK]))
        self.assertIsNotNone(lifetime_closure_error(proof, task_ids=[TASK], requested_task_ids=["d" * 32]))

    def test_captured_prefix_preservation_never_fabricates_a_native_seal(self):
        with tempfile.TemporaryDirectory(prefix="native-cancel-capture-") as temporary:
            directory = Path(temporary)
            raw = directory / "raw" / "stdout"
            raw.parent.mkdir()
            raw.write_bytes(b"first\nlast\n")
            capture = cancellation._capture(directory, b"first\n", {"task_id": TASK})
            self.assertFalse(capture["sealed"])
            self.assertFalse((directory / "provider.exit").exists())
            data = raw.read_bytes()
            seal = {"task_id": TASK, "raw_manifest": [{"path": "raw/stdout", "size": len(data),
                                                      "sha256": hashlib.sha256(data).hexdigest()}]}
            (directory / "provider.exit").write_text(json.dumps(seal))
            self.assertTrue(cancellation._capture(directory, b"first\n", {"task_id": TASK})["sealed"])
            raw.write_bytes(b"rewritten\n")
            with self.assertRaises(AcceptanceFailure):
                cancellation._capture(directory, b"first\n", {"task_id": TASK})


if __name__ == "__main__":
    unittest.main()
