"""Stage and interrupt a pending migration, retarget the successor and close its predecessor."""

from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.private_cli.leases.transition import private_fixture_transition
from scripts.acceptance.evidence.encoding import canonical_go_json
from scripts.acceptance.processes.control.contracts import command_closure_unproven
import hashlib
from scripts.acceptance.private_cli.installation import install_package_layout
from scripts.acceptance.private_cli.installation import install_supervisor_pair
import json
import os
from scripts.acceptance.private_cli.supervisor import predecessor_closed
from scripts.acceptance.private_cli.supervisor import capture_predecessor_shutdown_target
from scripts.acceptance.private_cli.supervisor import pueue_command
from scripts.acceptance.private_cli.supervisor import pueue_snapshot
from scripts.acceptance.private_cli.queue_policy import pueue_state
from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.directories.policy import require
from scripts.acceptance.private_cli.commands import run_json
from scripts.acceptance.private_cli.finalization import release_pending_predecessor
import time
import uuid
from scripts.acceptance.processes.observation import wait_until
from scripts.acceptance.private_cli.upgrade.installation import observe_installed_package


def _inspection_source_identity(binding: object) -> dict[str, str]:
    if not isinstance(binding, dict):
        raise RuntimeError("inspection migration source binding is missing")
    identity: dict[str, str] = {}
    # Match inspection.GroupGeneration's Go struct order, including its newline.
    for field in ("config_path", "config_digest", "resolved_config_sha256", "endpoint"):
        value = binding.get(field)
        if not isinstance(value, str) or not value:
            raise RuntimeError("inspection migration source has invalid " + field)
        identity[field] = value
    return identity


def _inspection_migration_directory(state, source):
    identity = _inspection_source_identity(source)
    directory = state / "inspection-group"
    request = read_json(directory / "request.json")
    require(isinstance(request, dict), "inspection root request is invalid")
    if _inspection_source_identity(request.get("supervisor")) == identity:
        return directory
    generation = hashlib.sha256(canonical_go_json(identity)).hexdigest()[:16]
    directory = state / ("inspection-group-" + generation)
    request = read_json(directory / "request.json")
    require(isinstance(request, dict) and _inspection_source_identity(request.get("supervisor")) == identity,
            "inspection generation request disagrees with migration source")
    return directory


def require_pending_successor(pending_libexec, state, supervisor):
    """Validate the reversible installed proposal without editing its executable paths."""
    migration = read_json(supervisor / "migration.json")
    require(not any(migration.get(name, False) for name in
                    ("legacy_shutdown_requested", "legacy_shutdown_dispatched",
                     "legacy_shutdown_acknowledged", "legacy_stopped")),
            "native migration crossed shutdown before its active-work refusal")
    require(migration.get("legacy_pid", 0) == 0 and migration.get("legacy_process_start", "") == "",
            "native migration captured shutdown provenance before its active-work refusal")
    group_directory = _inspection_migration_directory(state, migration.get("legacy"))
    group = read_json(group_directory / "migration.json")
    require(isinstance(group, dict), "accepted group proposal is invalid")
    require(group["successor_sha256"] == hashlib.sha256(canonical_go_json(group["successor"])).hexdigest(),
            "native migration fixture did not preserve Go's exact proposal identity")
    target = group["successor"]["supervisor"]
    require(target.get("executable_identity") == "installed-path-v1"
            and not target.get("client_sha256") and not target.get("daemon_sha256"),
            "accepted successor did not use installed-path identities")
    for member, field in (("pueue", "client"), ("pueued", "daemon")):
        selected = pending_libexec / member
        require(selected.is_file() and os.access(selected, os.X_OK)
                and target[field + "_executable"] == str(selected),
                "accepted successor did not select its actual installed " + member)
    require(migration["successor"]["executable"] == target["daemon_executable"],
            "accepted daemon identity disagrees with the installation proposal")


def stage_pending_package(
    *, attempted_task_ids, base, config, env, package_owner, real_client, state, supervisor_cleanups,
    source_root,
):
    package = package_owner.create("pending successor package", base / "pending-package", base).directory
    _install, _canonical, pending_libexec = install_package_layout(package_owner, source_root, package, False)
    install_supervisor_pair(pending_libexec)
    active = read_json(state / ".supervisor" / "supervisor.identity.json")["binding"]
    legacy_config = base / "upgrade-legacy-control.yml"
    with private_fixture_transition(state):
        predecessor = capture_predecessor_shutdown_target(config, state, legacy_config)
        # Register before any fallible step, including lease exit, so the finalizer owns the handle.
        legacy_cleanup = {
            "client": real_client,
            "env": env,
            "task_ids": attempted_task_ids,
            "predecessor": predecessor,
        }
        supervisor_cleanups.append(legacy_cleanup)
    # The capture proved these exact bytes are the canonical UTF-8 config.
    original_config = predecessor.backup_content.decode("utf-8")
    return pending_libexec, active, legacy_config, original_config, legacy_cleanup


def interrupt_pending_migration(
    *, active,
    capture_root,
    client,
    config,
    delegate,
    env,
    legacy_config,
    original_config,
    package_owner,
    pending_libexec,
    receipts,
    state,
):
    label = "native-upgrade-blocker-" + uuid.uuid4().hex
    numeric = pueue_command(
        client,
        config,
        env,
        ["add", "--stashed", "--print-task-id", "-l", label, "--", "/usr/bin/true"],
        capture_root=capture_root,
    ).strip()
    require(numeric.isdecimal(), "native upgrade blocker omitted its numeric ID")
    old_socket = active["endpoint"].removeprefix("unix:")
    new_socket = str(config.parent / "run" / "upgrade.sock")
    old_setting = "unix_socket_path: " + json.dumps(old_socket)
    require(original_config.count(old_setting) == 1, "native migration fixture could not locate its old socket")
    with private_fixture_transition(state):
        config.write_text(original_config.replace(old_setting, "unix_socket_path: " + json.dumps(new_socket)))
    blocked = run_json(
        delegate,
        env,
        ["--root", str(state), "supervisor", "migrate", "--json"],
        expected=(1,),
        receipt=receipts / "upgrade-active-work.json",
        capture_root=capture_root,
        capture_response=True,
    )
    require(
        blocked.get("supervisor_control", {}).get("state") == "blocked",
        "native migration did not preserve the stashed blocker",
    )
    with private_fixture_transition(state) as supervisor:
        require_pending_successor(pending_libexec, state, supervisor)
    row = pueue_snapshot(client, legacy_config, env, capture_root=capture_root)["tasks"].get(numeric)
    require(
        isinstance(row, dict) and row.get("label") == label and pueue_state(row) == "Stashed",
        "native upgrade blocker identity changed before removal",
    )
    pueue_command(client, legacy_config, env, ["remove", numeric], capture_root=capture_root)
    package_owner.rollback()
    require(not pending_libexec.exists(), "pending successor package was not removed")
    return new_socket


def await_pending_predecessor(capture_root, predecessor):
    stop_deadline = time.monotonic() + 30
    wait_until(
        lambda: predecessor_closed(predecessor, stop_deadline, capture_root=capture_root),
        timeout=30,
        description="captured predecessor process and endpoint closure",
    )


def run_pending_package_upgrade(
    delegate, client, real_client, state, config, env, receipts,
    supervisor_cleanups, attempted_task_ids, *, capture_root, fixture_base, source_root,
):
    """Retarget a reversible removed proposal, retaining immutable group history."""
    package_owner = DirectoryOwner()
    failure = None
    try:
        pending_libexec, active, legacy_config, original_config, legacy_cleanup = stage_pending_package(
            attempted_task_ids=attempted_task_ids, base=fixture_base, config=config, env=env,
            package_owner=package_owner, real_client=real_client,
            state=state, supervisor_cleanups=supervisor_cleanups, source_root=source_root,
        )
        interrupt_pending_migration(
            active=active, capture_root=capture_root, client=client, config=config,
            delegate=pending_libexec.parent / "install" / "delegate", env=env,
            legacy_config=legacy_config, original_config=original_config, package_owner=package_owner,
            pending_libexec=pending_libexec, receipts=receipts, state=state,
        )
        private_journal = state / ".supervisor" / "migration.json"
        private_migration = read_json(private_journal)
        require(isinstance(private_migration, dict)
                and _inspection_source_identity(private_migration.get("legacy")) == _inspection_source_identity(active),
                "accepted migration source disagrees with the active generation")
        group_directory = _inspection_migration_directory(state, active)
        root_group = state / "inspection-group"
        accepted_paths = (group_directory / "request.json", group_directory / "migration.json",
                          root_group / "request.json", root_group / "migration.json")
        accepted = {path: path.read_bytes() for path in accepted_paths}
        completed = root_group / "migration-complete.json"
        completed_history = completed.read_bytes() if completed.exists() else None
        proposal = read_json(group_directory / "migration.json")
        rows_before = pueue_snapshot(client, legacy_config, env, capture_root=capture_root).get("tasks")
        require(isinstance(rows_before, dict), "retarget queue rows are unavailable")
        retargeted = run_json(
            delegate, env, ["--root", str(state), "supervisor", "migrate", "--json"], expected=(0,),
            receipt=receipts / "upgrade-reversible-retarget.json", capture_root=capture_root, capture_response=True,
        )
        control = retargeted.get("supervisor_control")
        require(isinstance(control, dict) and control.get("state") == "migrated"
                and control.get("next_action") == "retry_dispatch",
                "migration did not complete reversible retarget")
        require(all(path.read_bytes() == content for path, content in accepted.items())
                and (completed_history is None or completed.read_bytes() == completed_history),
                "retarget rewrote immutable inspection proposal or root history")
        current = observe_installed_package(state, client.parent)
        require(current["client_executable"] == active["client_executable"]
                and current["daemon_executable"] == active["daemon_executable"],
                "retarget did not select the active installed pair")
        require(current["config_path"] == str(config)
                and current["endpoint"] == "unix:" + str(config.parent / "run" / "upgrade.sock"),
                "retarget did not publish the upgrade endpoint")
        completion = read_json(group_directory / "migration-complete.json")
        require(isinstance(completion, dict) and isinstance(completion.get("successor"), dict),
                "retarget completion is invalid")
        successor_sha256 = hashlib.sha256(canonical_go_json(completion["successor"])).hexdigest()
        require(completion.get("schema_version") == proposal["schema_version"]
                and completion.get("root_id") == proposal["root_id"]
                and completion.get("legacy_sha256") == proposal["legacy_sha256"]
                and completion["successor"].get("supervisor") == current
                and completion.get("successor_sha256") == successor_sha256
                and successor_sha256 != proposal["successor_sha256"],
                "retarget completion does not match the current generation")
        require(read_json(group_directory / ("migration-" + successor_sha256[:32] + ".json")) == completion,
                "retarget completion lacks its exact selected proposal")
        require(pueue_snapshot(client, config, env, capture_root=capture_root).get("tasks") == rows_before,
                "retarget changed or replayed queue rows")
        await_pending_predecessor(capture_root, legacy_cleanup["predecessor"])
        release_pending_predecessor(legacy_cleanup, supervisor_cleanups)
        return {
            "successor": "available-current-installation", "active_work_refused": True,
            "prepared_successor_removed": True, "reversible_retarget_completed": True,
            "inspection_proposals_preserved": True, "queue_rows_preserved": True,
            "predecessor_shutdown": "verified", "active_binding": current,
        }
    except BaseException as error:
        failure = error
        raise
    finally:
        if failure is not None and command_closure_unproven(failure):
            failure.add_note("installation child closure is unproven; retained " + str(fixture_base / "pending-package"))
            package_owner.release()
        else:
            package_owner.rollback()
