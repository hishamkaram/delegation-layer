"""Bounded native user-stop controls, outside the positive-result matrix."""

from __future__ import annotations

from collections.abc import Mapping
from dataclasses import dataclass
import hashlib
from pathlib import Path
import sys
import time

from scripts.acceptance.evidence.bounded_files import read_bounded_regular_file
from scripts.acceptance.evidence.files import digest, path_present, read_json, write_json
from scripts.acceptance.evidence.records import parse_json_output
from scripts.acceptance.evidence.validation import AcceptanceFailure, _task_identity, require
from scripts.acceptance.native.constants import CANCELLATION_GATE, MAX_RAW_BYTES, WATCH_SECONDS
from scripts.acceptance.native.constants import TIMEOUT_SOURCE_RUNNER_RESULTS, cancellation_budget
from scripts.acceptance.native.permissions import sealed_stdout
from scripts.acceptance.supervisor.queue_policy import done_result
from scripts.acceptance.native.question import interactive_request
from scripts.acceptance.tasks.publication import verify_collected_outcome


def requested_stop(response: Mapping[str, object], root_id: str, task_id: str) -> str:
    require(response.get("root_id") == root_id and response.get("task_id") == task_id,
            "cancellation targeted another task or root")
    stop = response.get("stop")
    if not (isinstance(stop, dict) and stop.get("requested") is True and
            stop.get("cause") == "user" and stop.get("attempted") is True and
            stop.get("in_flight") is True and _task_identity(stop.get("request_id"))):
        raise AcceptanceFailure("cancellation did not record an exact live user stop")
    request_id = stop["request_id"]
    require(isinstance(request_id, str), "cancellation request identity is invalid")
    return request_id


def stopped_by_request(status: Mapping[str, object], root_id: str,
                       task_id: str, request_id: str) -> bool:
    require(status.get("root_id") == root_id and status.get("task_id") == task_id,
            "cancellation observation changed task or root")
    outcome = status.get("outcome")
    require(status.get("publication") != "committed" and
            not (isinstance(outcome, dict) and outcome.get("verdict") == "committed"),
            "cancelled task falsely published successful completion")
    stops = status.get("stops")
    if not isinstance(stops, list):
        return False
    rows = [row for row in stops if isinstance(row, dict) and row.get("request_id") == request_id]
    require(len(rows) <= 1, "cancellation stop identity is ambiguous")
    if not rows:
        return False
    row = rows[0]
    require(row.get("cause") == "user" and row.get("requested") is True,
            "cancellation observation changed its stop cause")
    return row.get("terminated") is True


def _terminal_rejection(response: Mapping[str, object]) -> bool:
    outcome = response.get("outcome")
    return response.get("publication") == "rejected" and isinstance(outcome, dict) and outcome.get("verdict") == "rejected"


class _TerminalStopObservationUnavailable(AcceptanceFailure):
    """The outcome settled before the exact requested-stop proof was exposed."""


def validate_collection(response: Mapping[str, object], root_id: str, task_id: str, *, exit_code: int) -> None:
    """Accept only the public terminal stop reply or a clean rejected outcome.

    CLI collect owns the wire state. This scenario checks its cancellation
    partition; the publication verifier still owns rejected-outcome integrity.
    """
    require(type(response.get("schema_version")) is int and response.get("schema_version") == 1 and
            response.get("command") == "collect" and response.get("root_id") == root_id and
            response.get("task_id") == task_id, "cancelled collection changed its wire or task binding")
    outcome = response.get("outcome")
    if outcome is not None:
        require(type(exit_code) is int and exit_code == 4 and _terminal_rejection(response),
                "cancelled collection did not return a normal rejected outcome")
        if not isinstance(outcome, dict):
            raise AcceptanceFailure("cancelled rejected outcome is malformed")
        diagnostics = outcome.get("diagnostics")
        if diagnostics:
            first = diagnostics[0] if isinstance(diagnostics, list) else None
            require(isinstance(first, dict) and isinstance(first.get("code"), str) and bool(first["code"]) and
                    isinstance(first.get("message"), str) and bool(first["message"]) and
                    response.get("diagnostics") == diagnostics and
                    response.get("error") == f"{first['code']}: {first['message']}",
                    "cancelled collection changed its rejected diagnostic projection")
        else:
            require(diagnostics in (None, []) and response.get("diagnostics") in (None, []) and
                    response.get("error") in (None, ""),
                    "cancelled collection has an ancillary rejection error")
        failure = response.get("failure")
        require(failure is None or any(failure == {
                    "code": "provider_output_rejected", "stage": "collect", "next_action": action}
                    for action in ("stop_and_report", "recheck", "run_native_provider_login")),
                "cancelled collection has an ancillary rejection failure")
        return
    require(type(exit_code) is int and exit_code == 1 and
            response.get("publication") == "unknown" and response.get("payload") is None and
            response.get("status") == "interrupted" and response.get("pending") is None and
            response.get("error") == "task was interrupted before it published an outcome",
            "cancelled collection has no terminal interrupted observation")
    failure, continuation = response.get("failure"), response.get("continuation")
    require(isinstance(failure, dict) and failure.get("code") == "task_interrupted" and
            failure.get("stage") == "collect" and failure.get("next_action") == "stop_and_report",
            "cancelled collection has an unrelated failure decision")
    require(isinstance(continuation, dict) and continuation.get("resumable") is False and
            continuation.get("mode") == "native" and continuation.get("predecessor_task_id") == task_id and
            continuation.get("continue_command") in (None, "") and
            continuation.get("reason") == "task was cancelled by the user",
            "cancelled collection has no exact non-resumable user-stop decision")


def collect_cancelled(owner, task_id: str) -> dict[str, object]:
    # The shared collection convenience returns only JSON. Borrow the existing
    # control owner directly here because cancellation must also check its exit.
    process = owner.direct("cancel-collect", [*owner.task_command_prefix(), "collect", task_id,
        "--watch", "0s", "--json"], expected={1, 4}, timeout=45)
    result = process.result
    if not (isinstance(result, Mapping) and result.get("natural_wait") is True and
            type(result.get("exit_code")) is int):
        raise AcceptanceFailure("cancelled collection has no naturally observed control exit")
    code = result["exit_code"]
    if type(code) is not int:
        raise AcceptanceFailure("cancelled collection control exit is malformed")
    response = parse_json_output(process, "cancel-collect")
    write_json(owner.output / "cancel-collect.json", response)
    validate_collection(response, owner.root_id, task_id, exit_code=code)
    return response


def wait_requested_stop(owner, task_id: str, request_id: str, *, timeout: float = WATCH_SECONDS,
                        monotonic_fn=time.monotonic, sleep_fn=time.sleep,
                        name_prefix: str = "cancel-status") -> dict[str, object]:
    require(timeout > 0, "cancellation observation must have a finite positive bound")
    deadline, attempt = monotonic_fn() + timeout, 0
    while True:
        remaining = deadline - monotonic_fn()
        require(remaining > 0, "exact user-stop closure was not observed within the finite bound")
        status = owner.ops.status(f"{name_prefix}-{attempt}", task_id,
                                  expected={0, 1}, timeout=min(45, remaining))
        if stopped_by_request(status, owner.root_id, task_id, request_id):
            return status
        if _terminal_rejection(status):
            raise _TerminalStopObservationUnavailable(
                "terminal rejected outcome has no exact requested-stop observation; cancellation causality is unverified")
        attempt += 1
        sleep_fn(min(1, max(0, deadline - monotonic_fn())))


def _capture(directory: Path, prefix: bytes, binding: Mapping[str, str]) -> dict[str, object]:
    """A missing native seal remains explicit; it is never fabricated after stop."""
    seal_path = directory / "provider.exit"
    sealed = path_present(seal_path)
    if sealed:
        seal = read_json(seal_path)
        require(isinstance(seal, dict) and all(seal.get(key) == value for key, value in binding.items()),
                "cancelled provider seal changed its immutable task binding")
        data = sealed_stdout(directory, seal)
    else:
        data = read_bounded_regular_file(directory / "raw" / "stdout", MAX_RAW_BYTES)
    require(data.startswith(prefix), "cancellation lost or rewrote already captured provider output")
    return {"captured_before_cancel_bytes": len(prefix),
            "captured_before_cancel_sha256": hashlib.sha256(prefix).hexdigest(),
            "retained_bytes": len(data), "retained_sha256": hashlib.sha256(data).hexdigest(),
            "sealed": sealed}


@dataclass
class _StopAttempt:
    """The scenario alone owns its one public cancel attempt, including ambiguity."""

    attempted: bool = False
    request_id: str | None = None


def _send_cancel(owner, task: str, attempt: _StopAttempt, name: str) -> str:
    require(not attempt.attempted, "cancellation request must not be replayed")
    # Set before launching: a lost response must never cause a duplicate control.
    attempt.attempted = True
    command = [*owner.task_command_prefix(), "cancel", task, "--json"]
    response = parse_json_output(owner.direct(name, command, expected={0, 3}, timeout=45), name)
    write_json(owner.output / (name + ".json"), response)
    attempt.request_id = requested_stop(response, owner.root_id, task)
    return attempt.request_id


def _close_after_failure(owner, attempt: _StopAttempt, primary: BaseException) -> None:
    """Stop only this creator's admitted task; the existing finalizer owns disposal."""
    tasks = getattr(owner, "tasks", {})
    task = tasks.get("cancel") if isinstance(tasks, Mapping) else None
    root = getattr(owner, "root_id", None)
    control_error: BaseException | None = None
    stage = "admission-sync"
    try:
        # Admission can succeed before writing its auxiliary observation fails.
        # Reuse the existing positive-ownership filter, including its exact root,
        # label, declared attempt and numeric supervisor identity requirements.
        owner._sync_ops_owned_tasks()
        tasks = getattr(owner, "tasks", {})
        task = tasks.get("cancel") if isinstance(tasks, Mapping) else None
        root = getattr(owner, "root_id", None)
        if not isinstance(task, str) or not _task_identity(task) or not _task_identity(root):
            return
        stage = "task-stop"
        if not attempt.attempted:
            try:
                _send_cancel(owner, task, attempt, "cancel-failure-request")
            except BaseException as error:
                # The task may already have ended or the reply may be lost.
                # Observe its exact handle; never replay the control attempt.
                control_error = error
        status = owner.ops.status("cancel-failure-status", task, expected={0, 1}, timeout=45)
        require(status.get("root_id") == root and status.get("task_id") == task,
                "failure cleanup changed task or root")
        terminal = _terminal_rejection(status)
        if not terminal and status.get("liveness") != "ended":
            if attempt.request_id is None:
                raise AcceptanceFailure("cancellation response is ambiguous; no replay was attempted")
            try:
                wait_requested_stop(owner, task, attempt.request_id, name_prefix="cancel-failure-stop-status")
            except _TerminalStopObservationUnavailable:
                terminal = True
        # A recorded ready lease needs EOF before its paths can be released.
        # Failure before readiness leaves that observation to the finalizer.
        state = getattr(owner, "timeout_state", None)
        if not terminal and owner.scenario == "cancel-output" and getattr(state, "liveness", None) is not None:
            owner.wait_timeout_leases_closed()
        write_json(owner.output / "cancel-failure-stop.json", {
            "root_id": root, "task_id": task,
            "status": "terminal-outcome-observed" if terminal else "task-ended-observed",
            "request_id": attempt.request_id, "cancel_attempted": attempt.attempted,
            "control_error_type": type(control_error).__name__ if control_error is not None else None,
            "canonical_closure": "existing failure finalizer must still verify closure",
        })
    except BaseException as cleanup:
        # Preserve the original assertion/interrupt and report cleanup separately.
        primary.add_note("owned cancellation cleanup is unresolved: " + type(cleanup).__name__)
        print(f"Cancellation cleanup unresolved for root {root}, task {task}: {type(cleanup).__name__}",
              file=sys.stderr, flush=True)
        try:
            write_json(owner.output / "cancel-failure-stop.json", {
                "root_id": root, "task_id": task, "status": "unresolved",
                "stage": stage,
                "cancel_attempted": attempt.attempted, "request_id": attempt.request_id,
                "error_type": type(cleanup).__name__, "no_replay": True,
                "control_error_type": type(control_error).__name__ if control_error is not None else None,
            })
        except BaseException as report_error:
            primary.add_note("cancellation cleanup diagnostics could not be persisted: " + type(report_error).__name__)


def run(owner) -> int:
    attempt = _StopAttempt()
    failure: BaseException | None = None
    try:
        return _run(owner, attempt)
    except BaseException as error:
        failure = error
        raise
    finally:
        if failure is not None:
            _close_after_failure(owner, attempt, failure)


def _run(owner, attempt: _StopAttempt) -> int:
    budget = cancellation_budget(owner.args.cancel_budget)
    question = owner.scenario == "cancel-question"
    brief = (owner.interactive_brief("cancel-question") if question else
             owner.timeout_state.write_cancel_brief(owner.briefs))
    task = owner.dispatch("cancel", brief, budget=budget.requested,
                          environment=owner.launch_environment("predecessor"))
    if question:
        pending, _, _ = owner.wait_for_interaction(task, pending=True)
        interactive_request(pending)
    else:
        owner.record_timeout_liveness(task)
    directory, record, meta, _, _, _ = owner._request_binding(
        task, require_started_evidence=True, budget=budget.canonical, budget_nanos=budget.nanos)
    owner._validate_task_selection(task, record)
    predicate = owner._validate_task_policy(task, meta)
    session = owner.session_ref(task)
    before = {name: digest(directory / name) for name in ("task.json", "meta.json", "brief.md")}
    prefix = read_bounded_regular_file(directory / "raw" / "stdout", MAX_RAW_BYTES)
    require(bool(prefix), "cancellation had no captured provider output before its request")
    request_id = _send_cancel(owner, task, attempt, "cancel-request")
    status = wait_requested_stop(owner, task, request_id)
    row = owner.wait_done("cancel", task, expected_result=TIMEOUT_SOURCE_RUNNER_RESULTS)
    runner_result = done_result(row)
    require(isinstance(runner_result, str) and runner_result in TIMEOUT_SOURCE_RUNNER_RESULTS,
            "cancelled runner did not reach a supported terminal result")
    owner.ops.expect_terminal_result("cancel", runner_result)
    if not question:
        owner.wait_timeout_leases_closed()
    # Exit 1 is valid only for the exact interrupted-without-outcome wire
    # partition below. Exit 3 is still waiting, not terminal cancellation.
    collected = collect_cancelled(owner, task)
    require(collected.get("publication") != "committed" and not path_present(directory / "result.txt"),
            "cancelled task published a successful answer")
    if collected.get("outcome") is not None:
        outcome, _ = verify_collected_outcome(collected, directory, "rejected")
        require(outcome.get("root_id") == owner.root_id and outcome.get("task_id") == task and
                outcome.get("meta_sha256") == before["meta.json"] and
                outcome.get("spec_sha256") == before["task.json"] and outcome.get("predicate") == predicate,
                "cancelled outcome changed task or root")
    else:
        require(not path_present(directory / "outcome.json"), "collection hid a terminal outcome")
    capture = _capture(directory, prefix, {"root_id": owner.root_id, "task_id": task,
        "meta_sha256": before["meta.json"], "spec_sha256": before["task.json"]})
    require(before == {name: digest(directory / name) for name in before},
            "cancellation changed immutable request evidence")
    owner.shutdown()
    owner.success_receipt = {
        "gate": CANCELLATION_GATE, "status": "passed", "provider": owner.provider,
        "mode": owner.mode, "scenario": owner.scenario, "task_budget": budget.requested,
        "canonical_task_budget": budget.canonical, "outer_observation_seconds": WATCH_SECONDS,
        "tasks": {"cancel": task}, "provider_sessions": {"cancel": session},
        "stop_request_id": request_id, "stop_cause": "user", "publication": collected.get("publication"),
        "request_immutable": True, "captured_output": capture,
        "pending_question_observed": question, "provider_launches": 1, "replay_launches": 0,
        "controlled_output_observed": False,
        "tool_output_payload_retention": "unverified; raw capture prefix checked separately",
        "requested_model": getattr(owner.args, "model", None),
        "requested_effort": getattr(owner.args, "effort", None),
        "model_discovery": owner.model_discovery_summary,
        "native_mode": owner.native_mode_receipt(), "credentials_in_receipt": False,
        "stop_status": {"status": status.get("status"), "publication": status.get("publication")},
        **owner.provider_runtime_receipt(), **owner.lifecycle_receipt(),
    }
    return 0
