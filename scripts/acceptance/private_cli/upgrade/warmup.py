"""Establish the installed predecessor and capture immutable history for recovery."""

from scripts.acceptance.private_cli.pair_evidence import assert_state_supervisor_pair
from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.directories.policy import require
from scripts.acceptance.private_cli.commands import run_json
from scripts.acceptance.private_cli.supervisor import shutdown_private_supervisor
from scripts.acceptance.tasks.publication import snapshot
from scripts.acceptance.private_cli.upgrade.installation import observe_installed_package
from scripts.acceptance.private_cli.upgrade.live import prove_live_package_removal
from scripts.acceptance.private_cli.upgrade.live import prove_proactive_same_pair_upgrade


def prove_warm_installation(
    *, attempted_task_ids,
    brief,
    capture_root,
    client,
    collect,
    config,
    delegate,
    dispatch,
    env,
    old_delegate,
    old_libexec,
    state,
):
    first = dispatch(old_delegate, "upgrade-bootstrap", brief)
    collect(first, "upgrade-bootstrap")
    pair = assert_state_supervisor_pair(state, old_libexec)
    identity_path = state / ".supervisor" / "daemon.identity.json"
    identity_before = identity_path.read_bytes()
    binding_path = state / ".supervisor" / "supervisor.identity.json"
    binding_before = binding_path.read_bytes()
    warm = dispatch(delegate, "upgrade-warm-installation", brief)
    collect(warm, "upgrade-warm-installation")
    require(identity_path.read_bytes() == identity_before, "warm installed control rewrote the daemon identity")
    require(binding_path.read_bytes() == binding_before, "warm installed control rewrote the published binding")
    require(
        read_json(state / ".supervisor" / "supervisor.identity.json")["binding"]["daemon_executable"]
        == str(pair / "pueued"),
        "warm installed control changed the daemon installation",
    )
    shutdown_private_supervisor(
        client, config, env, state=state, task_ids=tuple(attempted_task_ids), capture_root=capture_root
    )
    return pair


def record_historical_package(
    *, brief,
    capture_root,
    collect,
    dispatch,
    env,
    old_delegate,
    old_libexec,
    receipts,
    state,
    workspace,
):
    legacy_binding = observe_installed_package(state, old_libexec)
    run_json(
        old_delegate,
        env,
        ["--root", str(state), "models", "--provider", "pi:json", "--cwd", str(workspace), "--json"],
        receipt=receipts / "upgrade-historical-models.json",
        capture_root=capture_root,
    )
    historical = dispatch(old_delegate, "upgrade-historical-task", brief)
    collect(historical, "upgrade-historical-task")
    historical_directory = state / "tasks" / historical["task_id"]
    require(
        read_json(historical_directory / "meta.json")["supervisor_config"] == legacy_binding,
        "historical task did not retain installation-bound metadata",
    )
    history = snapshot(historical_directory)
    return legacy_binding, historical, historical_directory, history


def prepare_upgrade_history(
    *, attempted_task_ids,
    brief,
    capture_root,
    client,
    collect,
    config,
    delegate,
    dispatch,
    env,
    old_delegate,
    old_libexec,
    receipts,
    remove_old_package,
    state,
    workspace,
    gate,
    waiter_directory,
    lease_nonce,
    evidence,
    memo_ledger,
):
    prove_warm_installation(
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
        state=state,
    )
    legacy_binding, historical, historical_directory, history = record_historical_package(
        brief=brief,
        capture_root=capture_root,
        collect=collect,
        dispatch=dispatch,
        env=env,
        old_delegate=old_delegate,
        old_libexec=old_libexec,
        receipts=receipts,
        state=state,
        workspace=workspace,
    )
    evidence["live_package_removal"] = prove_live_package_removal(
        brief=brief, capture_root=capture_root, client=client, collect=collect, config=config,
        delegate=delegate, dispatch=dispatch, env=env, gate=gate, historical_directory=historical_directory,
        history=history, lease_nonce=lease_nonce, memo_ledger=memo_ledger, old_delegate=old_delegate, old_libexec=old_libexec,
        receipts=receipts, remove_old_package=remove_old_package, state=state, waiter_directory=waiter_directory,
    )
    evidence["proactive_same_pair_upgrade"] = prove_proactive_same_pair_upgrade(
        delegate, env, state, config, receipts, capture_root=capture_root)
    # Retain the independent stopped-daemon migration case after the live proof.
    shutdown_private_supervisor(
        client, config, env, state=state, task_ids=tuple(attempted_task_ids), capture_root=capture_root
    )
    return legacy_binding, historical, historical_directory, history
