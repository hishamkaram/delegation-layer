"""Verify the stop command sequence against live leases and canonical closure."""

from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import sys
import time

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.private_cli import configuration as private_cli_configuration
from scripts.acceptance.private_cli.leases import gate as fixture_gate
from scripts.acceptance.private_cli import receipt as private_cli_receipt
from scripts.acceptance.private_cli.stop import scenario as stop_impl
from scripts.acceptance.private_cli import admission as admission_impl
from scripts.acceptance.private_cli.tests.capture.roots import set_up_private_capture_root
from scripts.acceptance.private_cli.stop.tests.evidence import BUDGET_DEADLINE
from scripts.acceptance.private_cli.stop.tests.evidence import BUDGET_DEADLINE_NS
from scripts.acceptance.private_cli.stop.tests.evidence import _silence_idle_status


class PrivateDefaultStopScenarioTests(unittest.TestCase):
    def setUp(self):
        super().setUp()
        self.capture_root = set_up_private_capture_root(self)

    def test_orchestration_requires_live_leases_and_canonical_closure(self):
        records = _run_stop_scenario(self)
        _assert_stop_expectations(self=self, **records)

    def test_user_stop_observation_refuses_undocumented_interruptions(self):
        user = {"continuation": {"resumable": True}}
        records = _run_stop_scenario(self, error="operational failure", ended_changes={"user": user})
        self.assertEqual([command[2] for command in records["calls"]], ["dispatch", "cancel", "status", "status"])
        self.assertEqual(records["lifecycle"], [
            "enter", "cancel", "closure", "interrupted:running", "interrupted:ended", "exit",
        ])
        self.assertEqual(records["lease_cleanup_calls"], [])
        self.assertEqual(len(records["dispatches"]), 1)

        budget = {"failure": {"code": "task_interrupted", "stage": "status", "next_action": "stop_and_report"}}
        records = _run_stop_scenario(self, error="operational failure", ended_changes={"budget": budget})
        self.assertEqual([command[2] for command in records["calls"]], [
            "dispatch", "cancel", "status", "status", "dispatch", "status", "status",
        ])
        self.assertEqual(records["lease_cleanup_calls"], [True])
        self.assertEqual(records["shutdown"], [])

    def test_closure_watches_follow_the_recorded_deadline_for_budget_and_stay_fixed_for_user(self):
        records = _run_stop_scenario(self, budget={"now_ns": BUDGET_DEADLINE_NS - 40 * 10**9})
        user_task, budget_task = records["dispatches"][0][0], records["dispatches"][1][0]
        self.assertEqual(records["closure_timeouts"], [(user_task, 30), (budget_task, 70), (records["attempted"][2], 120)])
        self.assertEqual(records["evidence"]["tasks"]["budget_stop"]["closure"]["budget_deadline"], {
            "deadline": BUDGET_DEADLINE, "termination_observed_at": "2026-10-14T00:00:02Z",
        })

    def test_an_already_past_deadline_keeps_the_fixed_closure_allowance(self):
        records = _run_stop_scenario(self, budget={"now_ns": BUDGET_DEADLINE_NS + 10**9})
        self.assertEqual(records["closure_timeouts"][1][1], 30)

    def test_a_lease_observed_at_or_after_the_deadline_is_refused_inside_the_cohort(self):
        for observed in (BUDGET_DEADLINE_NS, BUDGET_DEADLINE_NS + 1):
            with self.subTest(observed=observed):
                records = _run_stop_scenario(
                    self, error="strictly before its budget deadline", budget={"lease_observed_ns": observed}
                )
                self.assertEqual(len(records["closure_timeouts"]), 1)
                self.assertEqual(records["lifecycle"][-2:], ["enter", "exit"])
                self.assertEqual(records["lease_cleanup_calls"], [True])

    def test_a_malformed_recorded_deadline_fails_inside_the_cohort_before_closure(self):
        records = _run_stop_scenario(self, error="budget lifetime deadline", budget={"deadline": "soon"})
        self.assertEqual(len(records["closure_timeouts"]), 1)
        self.assertEqual(records["lifecycle"][-2:], ["enter", "exit"])

    def test_budget_closure_before_deadline_with_other_deadline_or_without_launch_is_refused(self):
        cases = (
            ({"terminated_at": "2026-10-14T00:00:00.999999999Z"}, "recorded before its deadline"),
            ({"closure_deadline": "2026-10-14T00:00:03Z"}, "deadline differs from the observed budget deadline"),
            ({"launches": []}, "launch"),
        )
        for budget, error in cases:
            with self.subTest(budget=budget):
                records = _run_stop_scenario(self, error=error, budget=budget)
                self.assertEqual(records["lifecycle"][-3:], ["enter", "closure", "exit"])
                self.assertEqual(records["lease_cleanup_calls"], [True])

    def test_wrong_user_closure_cause_precedes_status_observation(self):
        records = _run_stop_scenario(self, error="wrong termination cause", user_closure_cause="budget")
        self.assertEqual([command[2] for command in records["calls"]], ["dispatch", "cancel"])
        self.assertEqual(records["lifecycle"], ["enter", "cancel", "closure", "exit"])
        self.assertEqual(records["lease_cleanup_calls"], [])
        self.assertEqual(len(records["dispatches"]), 1)


def _run_stop_scenario(self, *, error=None, ended_changes=None, user_closure_cause="requested", budget=None):
    """Run the real stop orchestration over fixture commands and return its recorded effects."""
    with tempfile.TemporaryDirectory(prefix="delegate-default-stop-") as directory:
        root = Path(directory)
        state = root / "state"
        workspace = root / "workspace"
        workspace.mkdir()
        brief = root / "brief.md"
        brief.write_text("bounded stop fixture\n")
        gate_path = root / "gate"
        waiters = root / "waiters"
        waiters.mkdir()
        responses = root / "responses"
        responses.mkdir()
        provider = root / "pi"
        provider.write_text("#!/bin/sh\n")
        provider.chmod(0o700)
        receipt = private_cli_receipt.AcceptanceReceipt(
            root / "receipt.json", private_cli_configuration.DEFAULT_STOP_TASK_COUNT, 2,
            {"delegate": provider, "runner": provider,
             "pueue": provider, "pueued": provider},
        )
        records = {"attempted": [], "calls": [], "lease_cleanup_calls": [], "dispatches": [],
                   "lifecycle": [], "receipt": receipt, "closure_timeouts": []}
        budget = {"now_ns": BUDGET_DEADLINE_NS - 40 * 10**9, "lease_observed_ns": 1, "deadline": BUDGET_DEADLINE,
                  "closure_deadline": BUDGET_DEADLINE, "terminated_at": "2026-10-14T00:00:02Z",
                  "launches": [{"pid": 101}], **(budget or {})}
        status_reads = {}
        user_request_id = "u" * 32

        gate, run_json, live_lease, closure, shutdown, shutdown_private = _stop_scenario_callbacks(
            calls=records["calls"], dispatches=records["dispatches"], ended_changes=ended_changes or {},
            gate_path=gate_path, lease_cleanup_calls=records["lease_cleanup_calls"],
            lifecycle=records["lifecycle"], root=root, self=self, status_reads=status_reads,
            user_closure_cause=user_closure_cause, user_request_id=user_request_id,
            budget=budget, closure_timeouts=records["closure_timeouts"])
        records["shutdown"] = shutdown
        lifecycle = records["lifecycle"]
        assert isinstance(lifecycle, list)
        stray_files: list[dict[str, str]] = []
        records["stray_files"] = stray_files

        def prove_stray_files(**observed):
            self.assertEqual((gate.released, shutdown), (True, []), "the used root was not ended and still supervised")
            stray_files.append(observed["task_ids"])
            return {"planted_files": 1}

        def run():
            return stop_impl.run_default_stop_acceptance(
                delegate=provider, client=provider, state=state, workspace=workspace, brief=brief,
                gate=gate_path, waiter_directory=waiters,
                config=root / "pueue.yml", env={}, response_directory=responses, provider_fixture=provider,
                lease_nonce="e" * 32,
                run_receipt=receipt, attempted_task_ids=records["attempted"], capture_root=self.capture_root, disposal=None, supervisor_cleanups=[],
            )

        with patch.object(fixture_gate.LockedReleaseGate, "acquire", return_value=gate), \
                patch.object(stop_impl, "run_json", side_effect=run_json), \
                patch.object(admission_impl, "run_json", side_effect=run_json), \
                patch.object(time, "sleep"), \
                patch.object(stop_impl.time, "time_ns", return_value=budget["now_ns"]), \
                patch.object(stop_impl, "default_stop_live_lease", side_effect=live_lease), \
                patch.object(stop_impl, "await_managed_lifetime_closure", side_effect=closure), \
                patch.object(stop_impl, "prove_stray_files_ignored", side_effect=prove_stray_files), \
                patch.object(stop_impl, "shutdown_terminal_private_supervisor", side_effect=shutdown_private), \
                patch.object(stop_impl, "wait_for_pueue_state", side_effect=AssertionError("raw queue row wait")):
            if error is None:
                records["evidence"] = run()
            else:
                with self.assertRaisesRegex(RuntimeError, error):
                    run()
        return records


def _stop_scenario_callbacks(*, budget, calls, closure_timeouts, dispatches, ended_changes, gate_path,
                             lease_cleanup_calls, lifecycle, root, self, status_reads, user_closure_cause,
                             user_request_id):
    class Gate:
        def __init__(self, path):
            self.path = path
            self.released = False

        def release(self):
            self.released = True
            self.path.touch()

    gate = Gate(gate_path)

    class Cohort:
        def __enter__(self):
            lifecycle.append("enter")
            return self

        def __exit__(self, _error_type, _error, _traceback):
            lifecycle.append("exit")
            return False

        def remove_closed_fifos(self):
            lifecycle.append("remove")
            lease_cleanup_calls.append(True)
            return [{"state": "removed"}]

    run_json = _stop_command_callback(calls, dispatches, ended_changes, lifecycle, self, status_reads, user_request_id)
    def live_lease(_client, _config, _env, _state, response, _waiters, _nonce,
                  **_options):
        return ({
            "task_id": response["task_id"], "root_id": response["root_id"],
            "pid": 100 + len(dispatches), "scope_kind": "process-group",
            "assurance": "cooperative", "owner_sha256": "a" * 64,
            "registration_sha256": "b" * 64,
            "scope_plan_sha256": "c" * 64, "scope_id_sha256": "d" * 64,
            "path": root / (response["task_id"] + ".fifo"), "deadline": budget["deadline"],
        }, Cohort(), {"observed_at_unix_ns": budget["lease_observed_ns"], "acquire_elapsed_ns": 1})

    def closure(_state, task_ids, timeout=30):
        lifecycle.append("closure")
        task_id = tuple(task_ids)[0]
        closure_timeouts.append((task_id, timeout))
        is_user = task_id == dispatches[0][0]
        is_silence = len(dispatches) == 3 and task_id == dispatches[2][0]
        return {"tasks": {task_id: {
            "intent": {"deadline": "2026-10-14T00:05:00Z" if is_silence else (BUDGET_DEADLINE if is_user else budget["closure_deadline"]),
                        "created_at": "2026-10-14T00:00:00Z"},
            "registration": {"scope_kind": "process-group", "assurance": "cooperative"},
            "worker_wait": {"child_pid": 101, "result": "exit-error",
                             "exit_code": 143, "observed_at": "2026-10-14T00:00:01Z"},
            "launches": [{"pid": 101}] if is_user else budget["launches"],
            "termination": {"cause": "output-silence" if is_silence else (user_closure_cause if is_user else "budget"), "scope_empty": True,
                            "observed_at": "2026-10-14T00:01:30Z" if is_silence else ("2026-10-14T00:00:02Z" if is_user else budget["terminated_at"])},
        }}}

    shutdown = []

    def shutdown_private(*_args, **_kwargs):
        self.assertTrue(gate.released, "supervisor shutdown preceded fixture gate release")
        shutdown.append(True)
    return gate, run_json, live_lease, closure, shutdown, shutdown_private


def _stop_command_callback(calls, dispatches, ended_changes, lifecycle, self, status_reads, user_request_id):
    def run_json(_delegate, _env, args, **_options):
        command = args[2]
        calls.append(args)
        if command == "dispatch":
            task_id = args[args.index("--id") + 1]
            dispatches.append((task_id, args[args.index("--budget") + 1]))
            return {
                "root_id": "r" * 32, "task_id": task_id,
                "task_record": "created", "admission": "admitted",
            }
        if command == "cancel":
            lifecycle.append("cancel")
            self.assertEqual(args[3], dispatches[0][0])
            return {
                "root_id": "r" * 32, "task_id": args[3],
                "stop": {
                    "request_id": user_request_id, "cause": "user",
                    "requested": True, "attempted": True, "in_flight": True,
                    "terminated": False,
                },
            }
        self.assertEqual(command, "status")
        task_id = args[3]
        status_reads[task_id] = status_reads.get(task_id, 0) + 1
        identity = {"root_id": "r" * 32, "task_id": task_id}
        if task_id == dispatches[0][0]:
            if status_reads[task_id] > 1:
                observed = {**_user_interrupted_status(identity, user_request_id), **ended_changes.get("user", {})}
            else:
                observed = _user_pending_interruption_status(identity, user_request_id)
        elif len(dispatches) == 3 and task_id == dispatches[2][0]:
            observed = _silence_idle_status(task_id, identity["root_id"])
            if status_reads[task_id] == 1:
                observed["liveness"] = "running"
        else:
            self.assertEqual(task_id, dispatches[1][0])
            if status_reads[task_id] > 1:
                observed = {**_budget_timed_out_status(identity), **ended_changes.get("budget", {})}
            else:
                observed = {**identity, "liveness": "running", "stops": [{
                    "request_id": "budget", "cause": "budget",
                    "requested": True, "terminated": False, "observed_state": "running",
                }]}
        label = "interrupted" if observed.get("status") == "interrupted" else "status"
        liveness = observed["liveness"]
        if not isinstance(liveness, str):
            raise AssertionError("the status fixture must record textual liveness")
        lifecycle.append(label + ":" + liveness)
        return observed
    return run_json


def _user_interrupted_status(identity, request_id):
    """Mirror the documented `status --json` envelope after a native default user stop."""
    return {
        "schema_version": 1, "command": "status", **identity,
        "status": "interrupted", "admission": "admitted", "liveness": "ended", "publication": "unknown",
        "supervisor": {"matched": True, "state": "ended", "numeric_task_id": 0},
        "stops": [{
            "request_id": request_id, "cause": "user", "requested": True, "matched": False,
            "attempted": False, "numeric_task_id": 0, "in_flight": False,
            "observed_state": "ended", "terminated": True,
        }],
        "continuation": {"resumable": False, "mode": "native", "predecessor_task_id": identity["task_id"],
                         "reason": "task was cancelled by the user"},
        "failure": {"code": "task_interrupted", "stage": "status", "next_action": "stop_and_report"},
    }


def _user_pending_interruption_status(identity, request_id):
    """Mirror the `status --json` envelope a native user stop reports after closure, before the queue ends."""
    status = _user_interrupted_status(identity, request_id)
    return {
        **status, "liveness": "running",
        "supervisor": {"matched": True, "state": "running", "numeric_task_id": 0},
        "stops": [{**status["stops"][0], "observed_state": "", "terminated": False}],
    }


def _budget_timed_out_status(identity):
    return {
        **identity, "status": "timed_out", "liveness": "ended",
        "stops": [{"request_id": "budget", "cause": "budget", "requested": True,
                   "terminated": True, "observed_state": "ended"}],
    }


def _assert_stop_expectations(*, attempted, calls, closure_timeouts, dispatches, evidence, lease_cleanup_calls,
                              lifecycle, receipt, self, shutdown, stray_files):
    self.assertEqual([command[2] for command in calls], [
        "dispatch", "cancel", "status", "status", "dispatch", "status", "status", "dispatch", "status", "status",
    ])
    self.assertEqual(
        [budget for _, budget in dispatches],
        [private_cli_configuration.DEFAULT_STOP_TASK_BUDGET, private_cli_configuration.DEFAULT_STOP_BUDGET, private_cli_configuration.DEFAULT_STOP_TASK_BUDGET],
    )
    self.assertEqual(attempted, [dispatches[0][0], dispatches[1][0], dispatches[2][0]])
    self.assertEqual(stray_files, [{"user": attempted[0], "budget": attempted[1], "silence": attempted[2]}])
    self.assertEqual(evidence["stray_files"], {"planted_files": 1})
    self.assertEqual(evidence["scenario"], private_cli_configuration.DEFAULT_STOP_SCENARIO)
    self.assertEqual(set(evidence["tasks"]), {"user_stop", "budget_stop", "output_silence"})
    self.assertEqual(lease_cleanup_calls, [True, True, True])
    self.assertEqual(lifecycle, [
        "enter", "cancel", "closure", "interrupted:running", "interrupted:ended", "remove", "exit",
        "enter", "closure", "status:running", "status:ended", "remove", "exit",
        "enter", "closure", "status:running", "status:undetermined", "remove", "exit",
    ])
    self.assertEqual(
        evidence["tasks"]["output_silence"]["queue_ended_observation"],
        {
            "kind": "published-terminal-observation",
            "final_receipt": "status-default-stop-silence-001.json",
            "poll_receipts": [
                "status-default-stop-silence-000.json",
                "status-default-stop-silence-001.json",
            ],
            "poll_count": 2,
        },
    )
    self.assertEqual(
        evidence["tasks"]["user_stop"]["status"]["queue_ended_observation"],
        {
            "kind": "queue-ended-observation",
            "final_receipt": "status-default-stop-user-001.json",
            "poll_receipts": [
                "status-default-stop-user-000.json",
                "status-default-stop-user-001.json",
            ],
            "poll_count": 2,
        },
    )
    self.assertEqual(
        evidence["tasks"]["budget_stop"]["status"]["queue_ended_observation"],
        {
            "kind": "queue-ended-observation",
            "final_receipt": "status-default-stop-budget-001.json",
            "poll_receipts": [
                "status-default-stop-budget-000.json",
                "status-default-stop-budget-001.json",
            ],
            "poll_count": 2,
        },
    )
    self.assertEqual(
        evidence["tasks"]["user_stop"]["fixture_lease_cleanup"],
        [{"state": "removed"}],
    )
    self.assertEqual(evidence["tasks"]["user_stop"]["status"]["status"], "interrupted")
    self.assertEqual(
        evidence["tasks"]["user_stop"]["status"]["failure"],
        {"code": "task_interrupted", "next_action": "stop_and_report"},
    )
    self.assertNotIn("failure", evidence["tasks"]["budget_stop"]["status"])
    self.assertEqual(calls[3][2:], ["status", dispatches[0][0], "--json"])
    self.assertFalse(evidence["stop_poll_policy"]["override"])
    self.assertEqual(evidence["cleanup"]["fixture_waiter_entries"], 0)
    self.assertEqual(receipt.counts["dispatch_completed_count"], 3)
    self.assertEqual(receipt.counts["admitted_task_count"], 3)
    self.assertEqual(shutdown, [True])
