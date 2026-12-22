"""Verify warm upgrade readiness, daemon identity and queue ownership across package changes."""

from contextlib import ExitStack
from scripts.acceptance.private_cli.leases.fifo import LiveFIFOLeaseCohort
from scripts.acceptance.private_cli.leases.gate import LockedReleaseGate
from scripts.acceptance.private_cli.leases.transition import private_fixture_transition
from scripts.acceptance.private_cli.capacity.records import capacity_lease_specifications
import os
import re
import stat
from scripts.acceptance.private_cli.supervisor import pueue_snapshot
from scripts.acceptance.private_cli.supervisor import private_daemon_process_gone
from scripts.acceptance.private_cli.supervisor import private_shutdown_evidence
from scripts.acceptance.private_cli.queue_policy import pueue_state
from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.directories.policy import require
from scripts.acceptance.private_cli.commands import run_json
from scripts.acceptance.tasks.publication import snapshot
import time
from scripts.acceptance.processes.observation import wait_until
from scripts.acceptance.private_cli.upgrade.history import require_committed_history
from scripts.acceptance.private_cli.upgrade.installation import observe_installed_package


def _warm_authority_records(state):
    """Read provenance, including the absence of optional completed history."""
    with private_fixture_transition(state) as supervisor:
        records = {}
        for name in ("supervisor.identity.json", "daemon.identity.json", "migration-history.json"):
            path = supervisor / name
            require(not path.is_symlink() and (not path.exists() or path.is_file()),
                    "warm authority record is not a regular file: " + name)
            records[name] = path.read_bytes() if path.exists() else None
        return records


def _upgrade_live_leases(state, responses, waiter_directory, lease_nonce):
    def ready():
        specifications = capacity_lease_specifications(state, responses, waiter_directory, lease_nonce)
        if len(specifications) == len(responses) and all(item["path"].exists() for item in specifications):
            return specifications
        return False

    return wait_until(ready, timeout=45, description="live package-upgrade provider leases")


def _require_one_warm_queue_identity(state, response, client, config, env, capture_root):
    task_id = response["task_id"]
    receipt = read_json(state / "tasks" / task_id / "supervisor.ref.json")
    require(isinstance(receipt, dict) and receipt.get("task_id") == task_id
            and isinstance(receipt.get("label"), str) and bool(receipt["label"])
            and type(receipt.get("numeric_task_id")) is int and receipt["numeric_task_id"] >= 0,
            "warm dispatch has no exact durable supervisor receipt")
    rows = pueue_snapshot(client, config, env, capture_root=capture_root).get("tasks")
    require(isinstance(rows, dict), "warm dispatch queue snapshot is unavailable")
    matches = [row for row in rows.values() if isinstance(row, dict) and row.get("label") == receipt.get("label")]
    require(len(matches) == 1 and type(matches[0].get("id")) is int
            and matches[0]["id"] == receipt["numeric_task_id"]
            and pueue_state(matches[0]) == "Running",
            "warm dispatch did not retain exactly one matching running queue identity")


def _live_upgrade_report(response, operation_id=None, *, mode="reactive"):
    control = response.get("supervisor_control")
    require(isinstance(control, dict), "live upgrade omitted supervisor control")
    report = control.get("upgrade")
    require(isinstance(report, dict), "live upgrade omitted its committed operation")
    actual = report.get("operation_id")
    require(isinstance(actual, str) and re.fullmatch(r"upgrade-v1:[0-9a-f]{32}", actual) is not None,
            "live upgrade has no valid operation identity")
    require(operation_id is None or actual == operation_id, "live upgrade replaced its operation")
    require(report.get("mode") == mode, "live upgrade changed its authorization mode")
    return control, report


def _complete_live_upgrade(delegate, env, state, receipts, operation_id, *, capture_root, mode="reactive"):
    """Resume only acknowledged maintenance progress, never uncertain provider work."""
    deadline = time.monotonic() + 120
    attempt = 0

    def complete():
        nonlocal attempt
        attempt += 1
        arguments = ["--root", str(state), "supervisor", "ensure-owner"]
        if mode == "operation_required":
            arguments.extend(["--complete-upgrade", operation_id])
            if attempt == 1:
                arguments.append("--refresh-owner")
        arguments.append("--json")
        response = run_json(
            delegate, env, arguments,
            expected=(0, 3), timeout=None, deadline=deadline,
            receipt=receipts / ("upgrade-live-complete-%d.json" % attempt),
            capture_root=capture_root, capture_response=True,
        )
        pending_control = response.get("supervisor_control")
        if isinstance(pending_control, dict) and not pending_control.get("upgrade"):
            require(pending_control.get("state") == "blocked"
                    and pending_control.get("next_action") == "repeat_supervisor_ensure_owner"
                    and not response.get("error"),
                    "upgrade without an OP was not an acknowledged pending preflight")
            observed = run_json(
                delegate, env, ["--root", str(state), "supervisor", "status", "--json"],
                timeout=None, deadline=deadline,
                receipt=receipts / ("upgrade-live-preflight-status-%d.json" % attempt),
                capture_root=capture_root, capture_response=True,
            )
            _, existing = _live_upgrade_report(observed, operation_id, mode=mode)
            require(not existing.get("completed", False), "pending preflight changed its saved operation")
            return False
        control, report = _live_upgrade_report(response, operation_id, mode=mode)
        if report.get("completed") is True:
            require(control.get("state") == "migrated" and control.get("next_action") == "retry_dispatch",
                    "completed live handoff did not verify current admission readiness")
            return report
        require(report.get("phase") in ("draining", "authorized", "migrating")
                and control.get("next_action") == "repeat_supervisor_ensure_owner",
                "live handoff cannot resume its acknowledged pending phase")
        return False

    return wait_until(complete, timeout=120, description="explicit live installed-pair handoff")


def require_abandon_refused(delegate, env, state, operation_id, receipt, *, capture_root):
    """A refusal must concern the requested operation and preserve the active drain."""
    fence = state / ".supervisor" / "bootstrap.pending"
    before = fence.read_bytes()
    response = run_json(
        delegate, env, ["--root", str(state), "supervisor", "ensure-owner", "--abandon-upgrade", operation_id, "--json"],
        expected=(1,), receipt=receipt, capture_root=capture_root, capture_response=True,
    )
    control = response.get("supervisor_control")
    require(isinstance(control, dict) and control.get("reason_code") == "upgrade_operation_mismatch"
            and control.get("state") == "blocked" and response.get("error")
            and fence.read_bytes() == before, "unsafe abandonment was not refused with its fence intact")
    if "upgrade" in control:
        _, report = _live_upgrade_report(response, operation_id, mode="operation_required")
        require(report.get("phase") == "awaiting_installation" and not report.get("abandoned")
                and not report.get("completed"), "refusal changed the installation grant")


def prove_proactive_same_pair_upgrade(delegate, env, state, config, receipts, *, capture_root):
    """An explicit no-op installation still replaces the daemon, once per OP."""
    authority = _warm_authority_records(state)
    with private_fixture_transition(state):
        predecessor_pid = private_shutdown_evidence(config)[0]
        config_before = config.read_bytes()
    arguments = ["--root", str(state), "supervisor", "ensure-owner"]
    ready = run_json(delegate, env, [*arguments, "--json"],
                     receipt=receipts / "upgrade-current-noop.json", capture_root=capture_root,
                     capture_response=True)
    require(ready.get("status") == "owner_ready"
            and not ready.get("supervisor_control", {}).get("upgrade"),
            "ordinary current-pair ensure created an unnecessary upgrade")
    prepared = run_json(delegate, env, [*arguments, "--prepare-upgrade", "--json"],
                        receipt=receipts / "upgrade-proactive-prepare.json", capture_root=capture_root,
                        capture_response=True)
    control, report = _live_upgrade_report(prepared, mode="operation_required")
    operation_id = report["operation_id"]
    completion = ["delegate", *arguments, "--complete-upgrade", operation_id, "--refresh-owner", "--json"]
    require(report.get("phase") == "awaiting_installation" and not report.get("completed", False)
            and control.get("next_action") == "install_then_complete_upgrade"
            and report.get("completion_command") == completion,
            "proactive prepare omitted its exact completion authorization")
    fence = state / ".supervisor" / "bootstrap.pending"
    before = fence.read_bytes()
    require_abandon_refused(delegate, env, state, operation_id, receipts / "upgrade-granted-abandon.json",
                            capture_root=capture_root)
    pending = run_json(delegate, env, [*arguments, "--json"], expected=(3,),
                       receipt=receipts / "upgrade-proactive-unrelated-ensure.json", capture_root=capture_root,
                       capture_response=True)
    _, unchanged = _live_upgrade_report(pending, operation_id, mode="operation_required")
    require(unchanged.get("phase") == "awaiting_installation" and not unchanged.get("completed", False)
            and fence.read_bytes() == before and config.read_bytes() == config_before
            and _warm_authority_records(state) == authority,
            "ordinary ensure authorized or advanced a prepared installation")
    with private_fixture_transition(state):
        require(private_shutdown_evidence(config)[0] == predecessor_pid,
                "proactive prepare replaced the daemon before completion")
    # No installer runs: the same selected installed pair must get a fresh birth.
    _complete_live_upgrade(delegate, env, state, receipts, operation_id,
                           capture_root=capture_root, mode="operation_required")
    with private_fixture_transition(state):
        successor_pid = private_shutdown_evidence(config)[0]
    require(successor_pid != predecessor_pid, "same-pair completion reused its predecessor daemon")
    deadline = time.monotonic() + 30
    wait_until(lambda: private_daemon_process_gone(predecessor_pid, deadline, capture_root=capture_root),
               timeout=30, description="proactive predecessor PID absence")
    completed_authority = _warm_authority_records(state)
    owner_history = snapshot(state / "infrastructure")
    repeated = run_json(delegate, env, [*arguments, "--complete-upgrade", operation_id, "--refresh-owner", "--json"],
                        receipt=receipts / "upgrade-proactive-historical-repeat.json", capture_root=capture_root,
                        capture_response=True)
    repeated_control, repeated_report = _live_upgrade_report(repeated, operation_id, mode="operation_required")
    require(repeated_report.get("completed") is True
            and repeated_control.get("next_action") == "inspect_supervisor_status"
            and _warm_authority_records(state) == completed_authority
            and snapshot(state / "infrastructure") == owner_history
            and not fence.exists(),
            "historical completion repeated an upgrade or owner rotation")
    with private_fixture_transition(state):
        require(private_shutdown_evidence(config)[0] == successor_pid,
                "historical completion replaced the current daemon")
    return {"operation_id": operation_id, "same_pair_noop_installation": True, "granted_abandon_refused": True,
            "unrelated_ensure_preserved_fence": True, "fresh_daemon": True,
            "predecessor_native_pid_absent": True, "historical_repeat_no_effect": True}


def prove_live_package_removal(
    *, brief, capture_root, client, collect, config, delegate, dispatch, env, gate,
    historical_directory, history, lease_nonce, memo_ledger, old_delegate, old_libexec, receipts,
    remove_old_package, state, waiter_directory,
):
    """Remove the old installation while its daemon and an admitted task stay live."""
    waiting_brief = brief.with_name("upgrade-live-waiting.md")
    waiting_brief.write_text("DELEGATE_PRIVATE_UPGRADE_WAIT\n")
    with ExitStack() as cleanup:
        release = LockedReleaseGate.acquire(gate)
        cleanup.callback(release.release)
        gate_identity = os.stat(gate, follow_symlinks=False)
        original = dispatch(old_delegate, "upgrade-live-original", waiting_brief)
        specifications = _upgrade_live_leases(state, [original], waiter_directory, lease_nonce)
        original_cohort = LiveFIFOLeaseCohort.acquire(specifications, lease_nonce)
        cleanup.callback(original_cohort.close)
        original_directory = state / "tasks" / original["task_id"]
        inputs = {name: (original_directory / name).read_bytes()
                  for name in ("task.json", "meta.json", "submit.json", "supervisor.ref.json")}
        authority = _warm_authority_records(state)
        with private_fixture_transition(state):
            predecessor_pid = private_shutdown_evidence(config)[0]
        remove_old_package()
        require(not old_libexec.exists() and not old_delegate.exists(), "live old package was not removed")
        original_cohort.assert_live()
        # Ordinary dispatch must perform the first recovery, without a prior
        # ensure-owner preparing the missing helper or runtime receipt for it.
        fresh = dispatch(delegate, "upgrade-live-fresh", waiting_brief)
        fresh_specifications = _upgrade_live_leases(state, [fresh], waiter_directory, lease_nonce)
        fresh_cohort = LiveFIFOLeaseCohort.acquire(fresh_specifications, lease_nonce)
        cleanup.callback(fresh_cohort.close)
        fresh_directory = state / "tasks" / fresh["task_id"]
        fresh_inputs = {name: (fresh_directory / name).read_bytes() for name in inputs}
        original_cohort.assert_live()
        fresh_cohort.assert_live()
        scheduling_path = state / ".supervisor" / "ordinary-scheduling.json"
        scheduling_before = scheduling_path.read_bytes()
        scheduling = read_json(scheduling_path)
        runtime = scheduling.get("supervisor") if isinstance(scheduling, dict) else None
        require(isinstance(runtime, dict) and runtime.get("client_executable") == str(client)
                and runtime.get("daemon_executable") == str(client.parent / "pueued"),
                "live dispatch did not select the current installed pair")
        with private_fixture_transition(state):
            require(private_shutdown_evidence(config)[0] == predecessor_pid,
                    "warm recovery replaced the original daemon before draining")
        operation_id = None
        for attempt in range(2):
            prepared = run_json(
                delegate, env, ["--root", str(state), "supervisor", "ensure-owner", "--json"],
                expected=(3,), receipt=receipts / ("upgrade-live-drain-%d.json" % attempt),
                capture_root=capture_root, capture_response=True,
            )
            control, report = _live_upgrade_report(prepared, operation_id)
            operation_id = report["operation_id"]
            require(report.get("phase") == "draining" and not report.get("completed", False)
                    and control.get("active_work") == "present"
                    and control.get("migration_readiness") == "blocked"
                    and control.get("next_action") == "wait_for_legacy_work",
                    "live tasks did not block the explicit upgrade drain")
            original_cohort.assert_live()
            fresh_cohort.assert_live()
            with private_fixture_transition(state):
                require(private_shutdown_evidence(config)[0] == predecessor_pid,
                        "upgrade drain replaced the original daemon before task closure")
        require(scheduling_path.read_bytes() == scheduling_before,
                "draining ensure-owner changed the runtime scheduling receipt")
        original_cohort.assert_live()
        fresh_cohort.assert_live()
        _require_one_warm_queue_identity(state, fresh, client, config, env, capture_root)
        require(_warm_authority_records(state) == authority, "warm repair changed daemon provenance or history")
        require_committed_history(historical_directory, history, memo_ledger, "warm repair changed committed task history")
        release.release()
        collect(fresh, "upgrade-live-fresh")
        collect(original, "upgrade-live-original")
        require(all((original_directory / name).read_bytes() == data for name, data in inputs.items()),
                "warm repair changed the original active task's immutable inputs")
        require(_warm_authority_records(state) == authority, "warm task completion changed daemon provenance or history")
        require_committed_history(historical_directory, history, memo_ledger, "warm task completion changed committed task history")
        _complete_live_upgrade(delegate, env, state, receipts, operation_id, capture_root=capture_root)
        predecessor_deadline = time.monotonic() + 30
        wait_until(lambda: private_daemon_process_gone(predecessor_pid, predecessor_deadline,
                                                     capture_root=capture_root),
                   timeout=30, description="original removed-keg daemon PID absence")
        observe_installed_package(state, client.parent)
        require(_warm_authority_records(state) != authority,
                "explicit handoff retained the deleted installation's published generation")
        successor = dispatch(delegate, "upgrade-after-handoff", brief)
        successor_meta = read_json(state / "tasks" / successor["task_id"] / "meta.json")
        successor_binding = successor_meta.get("supervisor_config")
        require(isinstance(successor_binding, dict)
                and successor_binding.get("client_executable") == str(client)
                and successor_binding.get("daemon_executable") == str(client.parent / "pueued"),
                "post-handoff task did not record the installed pair")
        collect(successor, "upgrade-after-handoff")
        require(all((original_directory / name).read_bytes() == data for name, data in inputs.items())
                and all((fresh_directory / name).read_bytes() == data for name, data in fresh_inputs.items()),
                "explicit handoff changed an admitted task's immutable inputs")
        require_committed_history(historical_directory, history, memo_ledger, "explicit handoff changed committed task history")
    visible = os.stat(gate, follow_symlinks=False)
    require(stat.S_ISREG(visible.st_mode) and visible.st_uid == os.getuid()
            and (visible.st_dev, visible.st_ino) == (gate_identity.st_dev, gate_identity.st_ino),
            "warm release gate was replaced before owned cleanup")
    gate.unlink()
    return {"original_task": original["task_id"], "fresh_task": fresh["task_id"],
            "successor_task": successor["task_id"], "upgrade_operation_id": operation_id,
            "old_install_removed_while_active": True, "active_task_survived": True,
            "runtime_receipt_refreshed": True, "first_recovery_by_dispatch": True,
            "one_fresh_queue_identity": True,
            "provenance_preserved_until_tasks_closed": True, "immutable_history_preserved": True,
            "installed_pair_handoff_completed": True, "predecessor_native_pid_absent": True}
