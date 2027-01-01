"""Orchestrate private supervisor recovery and capacity proof through the installed CLI."""

from scripts.acceptance.private_cli.configuration import COLLECT_TIMEOUT_SECONDS
from scripts.acceptance.private_cli.configuration import COLLECT_WATCH
from scripts.acceptance.private_cli.fixture.upgrade import require_probe_launches
from scripts.acceptance.private_cli.fixture.upgrade import write_probe_brief
from scripts.acceptance.private_cli.leases.fifo import LiveFIFOLeaseCohort
from scripts.acceptance.private_cli.leases.gate import LockedReleaseGate
from scripts.acceptance.private_cli.pair_evidence import assert_state_supervisor_pair
from scripts.acceptance.private_cli.supervisor import await_managed_lifetime_closure_until
from scripts.acceptance.private_cli.capacity.records import capacity_lease_specifications
from scripts.acceptance.private_cli.capacity.ownership import prove_lifetime_owner_cohort
from scripts.acceptance.evidence.files import path_present
from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.directories.policy import require
from scripts.acceptance.private_cli.commands import run_json
import time
import uuid
from scripts.acceptance.processes.observation import wait_until
from scripts.acceptance.private_cli.upgrade.abandon import prove_blocked_preparation
from scripts.acceptance.private_cli.upgrade.abandon import prove_reopened_admission
from scripts.acceptance.private_cli.upgrade.history import ClosureMemoLedger
from scripts.acceptance.private_cli.upgrade.history import require_committed_history
from scripts.acceptance.private_cli.upgrade.pending import run_pending_package_upgrade
from scripts.acceptance.private_cli.upgrade.warmup import prepare_upgrade_history


def _upgrade_task_operations(
    *, attempted_task_ids, capture_root, delegate, env, evidence, receipts, run_receipt, state, workspace,
    closure_reader=None,
):
    def dispatch(binary, name, task_brief, *, expect_blocked=False):
        task_id = uuid.uuid4().hex
        directory = state / "tasks" / task_id
        if expect_blocked:
            require(not path_present(directory), "the dispatch probe requires a new task ID")
        attempted_task_ids.append(task_id)
        response = run_json(
            binary,
            env,
            [
                "--root",
                str(state),
                "dispatch",
                "--provider",
                "pi:json",
                "--id",
                task_id,
                "--brief",
                str(task_brief),
                "--cwd",
                str(workspace),
                "--permission",
                "read-only",
                "--budget",
                "5m",
                "--interactive=false",
                "--json",
            ],
            expected=(2,) if expect_blocked else (0,),
            receipt=receipts / (name + ".json"),
            capture_root=capture_root,
            capture_response=True,
        )
        if expect_blocked:
            # An explicit --id yields task_record=unknown even on pre-creation
            # failures. Check the isolated store independently before cleanup.
            failure = response.get("failure")
            require(response.get("task_id") == task_id and response.get("task_record") == "unknown"
                    and response.get("admission") == "unknown" and not path_present(directory)
                    and isinstance(failure, dict) and failure.get("stage") == "start-supervisor",
                    "drain did not refuse this exact dispatch before creating its task")
            attempted_task_ids.remove(task_id)
            run_receipt.increment("dispatch_completed_count")
            return response
        require(
            response.get("task_record") == "created"
            and response.get("task_id") == task_id
            and response.get("admission") == "admitted"
            and not response.get("failure"),
            "upgrade scenario dispatch was not admitted: " + name,
        )
        run_receipt.increment("dispatch_completed_count")
        run_receipt.increment("admitted_task_count")
        evidence["tasks"].append(task_id)
        return response

    def collect(response, name):
        task_id = response["task_id"]
        run_json(
            delegate,
            env,
            ["--root", str(state), "status", task_id, "--json"],
            receipt=receipts / (name + "-status.json"),
            capture_root=capture_root,
        )
        result = run_json(
            delegate,
            env,
            ["--root", str(state), "collect", task_id, "--watch", COLLECT_WATCH, "--json"],
            timeout=COLLECT_TIMEOUT_SECONDS,
            receipt=receipts / (name + "-collect.json"),
            capture_root=capture_root,
        )
        require(
            result.get("outcome", {}).get("verdict") == "committed", "upgrade scenario task did not commit: " + name
        )
        closure = await_managed_lifetime_closure_until(
            state, (task_id,), time.monotonic() + 30, reader=closure_reader,
        )
        run_receipt.increment("collected_task_count")
        return closure

    return dispatch, collect


def _prove_recovered_capacity(
    *, brief, capture_root, collect, delegate, dispatch, env, evidence, gate, historical, lease_nonce, receipts,
    run_receipt, state, waiter_directory
):
    waiting_brief = brief.with_name("upgrade-waiting.md")
    waiting_brief.write_text("DELEGATE_PRIVATE_UPGRADE_WAIT\n")
    probe = write_probe_brief(brief.with_name("upgrade-probe.md"), lease_nonce)
    release = LockedReleaseGate.acquire(gate)
    cohort = None
    try:
        responses = [dispatch(delegate, "upgrade-recovered-%d" % i, waiting_brief) for i in range(2)]

        def live_specifications():
            specifications = capacity_lease_specifications(state, responses, waiter_directory, lease_nonce)
            if len(specifications) == 2 and all(item["path"].exists() for item in specifications):
                return specifications
            return False

        specifications = wait_until(live_specifications, timeout=45, description="recovered live provider leases")
        cohort = LiveFIFOLeaseCohort.acquire(specifications, lease_nonce)
        cohort.assert_live()
        evidence["live_owner_proof"] = prove_lifetime_owner_cohort(specifications, cohort)
        run_receipt.update_counts(running_task_count=2, live_lease_count=2)
        operation_id, authority = prove_blocked_preparation(
            delegate=delegate, env=env, state=state, receipts=receipts, capture_root=capture_root,
            dispatch=dispatch, brief=probe,
        )
        require_probe_launches(gate, lease_nonce)
        cohort.assert_live()
        release.release()
        # A pending drain may deny queue inspection before final publication.
        # Establish natural closure without asking the supervisor to reopen.
        await_managed_lifetime_closure_until(
            state, tuple(response["task_id"] for response in responses), time.monotonic() + 30,
        )
        collect(historical, "upgrade-historical-during-preparation")
    finally:
        release.release()
        if cohort is not None:
            cohort.close()
    evidence["abandonment"] = prove_reopened_admission(
        delegate=delegate, env=env, state=state, receipts=receipts, capture_root=capture_root,
        dispatch=dispatch, collect=collect, brief=probe, operation_id=operation_id, authority=authority,
        gate=gate, lease_nonce=lease_nonce,
    )
    for index, response in enumerate(responses):
        collect(response, "upgrade-recovered-%d" % index)


def finish_upgrade_recovery(
    *, attempted_task_ids,
    brief,
    capture_root,
    client,
    collect,
    config,
    delegate,
    dispatch,
    env,
    evidence,
    fixture_base,
    source_root,
    gate,
    historical,
    historical_directory,
    history,
    lease_nonce,
    legacy_binding,
    memo_ledger,
    real_client,
    receipts,
    run_receipt,
    state,
    supervisor_cleanups,
    upgraded_libexec,
    waiter_directory,
):
    migrated = run_json(
        delegate, env, ["--root", str(state), "supervisor", "migrate", "--json"],
        timeout=120,
        receipt=receipts / "upgrade-supervisor-migrate.json",
        phase="supervisor-migration",
        capture_root=capture_root,
        capture_response=True,
    )
    control = migrated.get("supervisor_control")
    require(isinstance(control, dict) and control.get("state") == "migrated"
            and control.get("next_action") == "retry_dispatch",
            "upgrade migration did not authorize recovered capacity")
    _prove_recovered_capacity(
        brief=brief, capture_root=capture_root, collect=collect, delegate=delegate, dispatch=dispatch,
        env=env, evidence=evidence, gate=gate, historical=historical, lease_nonce=lease_nonce, receipts=receipts,
        run_receipt=run_receipt, state=state, waiter_directory=waiter_directory,
    )
    collect(historical, "upgrade-historical-after-removal")
    require_committed_history(historical_directory, history, memo_ledger, "upgrade recovery mutated historical task evidence")
    active = read_json(state / ".supervisor" / "supervisor.identity.json")["binding"]
    require(
        active["client_executable"] == str(upgraded_libexec / "pueue")
        and active["daemon_executable"] == str(upgraded_libexec / "pueued"),
        "removed-package recovery did not select the current installation",
    )
    require(
        active.get("executable_identity") == "installed-path-v1"
        and not active.get("client_sha256") and not active.get("daemon_sha256"),
        "removed-package recovery did not publish installed-path identity",
    )
    for name in ("migration.json", "bootstrap.pending", "identity.pending.json"):
        require(not (state / ".supervisor" / name).exists(), "recovery stranded " + name)
    assert_state_supervisor_pair(state, upgraded_libexec)
    evidence["pending_package_upgrade"] = run_pending_package_upgrade(
        delegate=delegate,
        client=client,
        real_client=real_client,
        state=state,
        config=config,
        env=env,
        receipts=receipts,
        supervisor_cleanups=supervisor_cleanups,
        attempted_task_ids=attempted_task_ids,
        capture_root=capture_root,
        fixture_base=fixture_base,
        source_root=source_root,
    )
    require_committed_history(historical_directory, history, memo_ledger, "reversible retarget mutated historical task evidence")
    evidence.update(
        retired_binding=legacy_binding,
        active_binding=read_json(state / ".supervisor" / "supervisor.identity.json")["binding"],
        preserved_task_snapshot=history,
        recovered_running_tasks=2,
        predecessor_shutdown="verified",
    )


def run_supervisor_upgrade_recovery(
    old_delegate,
    delegate,
    client,
    old_libexec,
    upgraded_libexec,
    state,
    workspace,
    brief,
    gate,
    waiter_directory,
    config,
    env,
    receipts,
    lease_nonce,
    run_receipt,
    attempted_task_ids,
    remove_old_package,
    real_client,
    supervisor_cleanups,
    *,
    capture_root,
    fixture_base,
    source_root,
):
    """Prove warm installed control, package removal, and reversible successor retargeting."""
    evidence = {"historical_state": "original-installed-records", "tasks": []}
    run_receipt.add_details(supervisor_upgrade_recovery=evidence)

    dispatch, collect = _upgrade_task_operations(
        attempted_task_ids=attempted_task_ids, capture_root=capture_root, delegate=delegate, env=env,
        evidence=evidence, receipts=receipts, run_receipt=run_receipt, state=state, workspace=workspace
    )
    memo_ledger = ClosureMemoLedger()
    legacy_binding, historical, historical_directory, history = prepare_upgrade_history(
        attempted_task_ids=attempted_task_ids,
        brief=brief,
        capture_root=capture_root,
        client=client,
        collect=collect,
        config=config,
        delegate=delegate,
        dispatch=dispatch,
        env=env,
        old_delegate=old_delegate,
        old_libexec=old_libexec,
        receipts=receipts,
        remove_old_package=remove_old_package,
        state=state,
        workspace=workspace,
        gate=gate,
        waiter_directory=waiter_directory,
        lease_nonce=lease_nonce,
        evidence=evidence,
        memo_ledger=memo_ledger,
    )
    finish_upgrade_recovery(
        attempted_task_ids=attempted_task_ids,
        brief=brief,
        capture_root=capture_root,
        client=client,
        collect=collect,
        config=config,
        delegate=delegate,
        dispatch=dispatch,
        env=env,
        evidence=evidence,
        fixture_base=fixture_base,
        source_root=source_root,
        gate=gate,
        historical=historical,
        historical_directory=historical_directory,
        history=history,
        lease_nonce=lease_nonce,
        legacy_binding=legacy_binding,
        memo_ledger=memo_ledger,
        real_client=real_client,
        receipts=receipts,
        run_receipt=run_receipt,
        state=state,
        supervisor_cleanups=supervisor_cleanups,
        upgraded_libexec=upgraded_libexec,
        waiter_directory=waiter_directory,
    )
