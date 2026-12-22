"""Exercise a reversible preparation across independent CLI invocations."""

import time
import uuid

from scripts.acceptance.directories.policy import require
from scripts.acceptance.evidence.files import path_present
from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.private_cli.capture import run_captured_text_command
from scripts.acceptance.private_cli.commands import run_json
from scripts.acceptance.private_cli.fixture.upgrade import require_probe_launches
from scripts.acceptance.private_cli.upgrade.live import _live_upgrade_report
from scripts.acceptance.private_cli.upgrade.live import _warm_authority_records
from scripts.acceptance.private_cli.upgrade.live import require_abandon_refused
from scripts.acceptance.processes.observation import wait_until


def prove_blocked_preparation(*, delegate, env, state, receipts, capture_root, dispatch, brief):
    """The preparation exits while real work runs, leaving its exact drain behind."""
    authority = _warm_authority_records(state)
    response = run_json(
        delegate, env, ["--root", str(state), "supervisor", "ensure-owner", "--prepare-upgrade", "--json"],
        expected=(3,), receipt=receipts / "upgrade-interrupted-prepare.json",
        capture_root=capture_root, capture_response=True,
    )
    control, report = _live_upgrade_report(response, mode="operation_required")
    operation_id = report["operation_id"]
    fence = state / ".supervisor" / "bootstrap.pending"
    saved = read_json(fence).get("drain_v1")
    require(isinstance(saved, dict) and saved.get("operation_id") == operation_id
            and saved.get("phase") == report.get("phase") == "draining"
            and saved.get("mode") == "operation_required" and not report.get("completion_command")
            and not report.get("completed") and not report.get("abandoned")
            and control.get("state") == "blocked" and control.get("active_work") == "present"
            and control.get("next_action") == "wait_for_legacy_work",
            "busy preparation did not retain its unauthorized drain")
    wrong = "upgrade-v1:" + uuid.uuid4().hex
    require(wrong != operation_id, "refusal probe reused the preparation identity")
    require_abandon_refused(delegate, env, state, wrong, receipts / "upgrade-wrong-abandon.json",
                            capture_root=capture_root)
    tasks = state / "tasks"
    before = set(tasks.iterdir())
    refused = dispatch(delegate, "upgrade-blocked-dispatch", brief, expect_blocked=True)
    require(refused.get("root_id") == saved["root"]["id"] and set(tasks.iterdir()) == before,
            "blocked dispatch changed the set of ordinary tasks")
    guidance = refused.get("error")
    require(isinstance(guidance, str) and "delegate supervisor status --json" in guidance
            and "same root" in guidance and "keep its operation ID" in guidance and "original task ID" in guidance,
            "blocked dispatch omitted same-root status or operation and task identity guidance")
    status = run_json(delegate, env, ["--root", str(state), "supervisor", "status", "--json"],
                      receipt=receipts / "upgrade-interrupted-status.json",
                      capture_root=capture_root, capture_response=True)
    _, retained = _live_upgrade_report(status, operation_id, mode="operation_required")
    require(retained.get("phase") == "draining" and read_json(fence).get("drain_v1") == saved,
            "blocked dispatch or status changed the pending operation")
    return operation_id, authority


def require_released(response, operation_id):
    control, report = _live_upgrade_report(response, operation_id, mode="operation_required")
    require(report.get("phase") == "draining" and report.get("abandoned") is True
            and not report.get("completed") and not report.get("completion_command")
            and control.get("state") == "upgrade_abandoned" and control.get("next_action") == "inspect_supervisor_status"
            and response.get("status") != "owner_ready" and not response.get("error"),
            "abandonment did not report release independently of installation and readiness")


def await_release(delegate, env, arguments, receipts, operation_id, *, capture_root):
    """Repeat only an explicitly pending release of the original operation."""
    deadline = time.monotonic() + 45
    attempt = 0

    def release():
        nonlocal attempt
        attempt += 1
        receipt = receipts / ("upgrade-abandon-%d.json" % attempt)
        response = run_json(delegate, env, [*arguments, "--json"], expected=(0, 3),
                            timeout=None, deadline=deadline, receipt=receipt,
                            capture_root=capture_root, capture_response=True)
        if read_json(receipt)["exit_code"] == 0:
            require_released(response, operation_id)
            return True
        control, report = _live_upgrade_report(response, operation_id, mode="operation_required")
        require(control.get("state") == "blocked" and not response.get("error")
                and control.get("next_action") in ("repeat_supervisor_ensure_owner", "repeat_abandon_upgrade")
                and report.get("phase") == "draining" and not report.get("completion_command")
                and not report.get("completed") and not report.get("abandoned"),
                "abandonment did not authorize retrying the exact release")
        return False

    wait_until(release, timeout=45, description="release of the exact interrupted preparation")


def prove_reopened_admission(*, delegate, env, state, receipts, capture_root, dispatch, collect, brief,
                             operation_id, authority, gate, lease_nonce):
    """A lost release reply must be recoverable without a handoff or a second launch."""
    arguments = ["--root", str(state), "supervisor", "ensure-owner", "--abandon-upgrade", operation_id]
    await_release(delegate, env, arguments, receipts, operation_id, capture_root=capture_root)
    fence = state / ".supervisor" / "bootstrap.pending"
    require(not path_present(fence), "successful abandonment left admission fenced")
    repeat = run_captured_text_command([str(delegate), *arguments], env, 45, capture_root=capture_root)
    fields = repeat.stdout.split()
    require(repeat.returncode == 0 and "state=upgrade_abandoned" in fields
            and "operation_id=" + operation_id in fields and "completed=false" in fields
            and "next_action=inspect_supervisor_status" in fields and "completion_command=" not in repeat.stdout,
            "human replay did not identify the same released operation")
    require(not path_present(fence) and _warm_authority_records(state) == authority,
            "releasing the preparation changed the daemon, migration history or admission fence")
    require_probe_launches(gate, lease_nonce)
    fresh = dispatch(delegate, "upgrade-after-abandon", brief)
    closure = collect(fresh, "upgrade-after-abandon")
    pids = require_probe_launches(gate, lease_nonce, closure["tasks"][fresh["task_id"]]["launches"])
    require(_warm_authority_records(state) == authority, "reopened admission replaced the original daemon")
    return {"operation_id": operation_id, "blocked_dispatch_not_created": True, "wrong_operation_refused": True,
            "human_repeat_no_effect": True, "daemon_preserved": True, "fresh_task": fresh["task_id"],
            "fresh_launches": len(pids)}
