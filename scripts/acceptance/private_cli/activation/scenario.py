"""Exercise a packaged update with two live tasks and a queued third task."""

from contextlib import ExitStack
from concurrent.futures import ThreadPoolExecutor
import time
from pathlib import Path

from scripts.acceptance.directories.policy import require
from scripts.acceptance.processes.observation import wait_until
from scripts.acceptance.lifetime.closure import validate_managed_lifetime_closure
from scripts.acceptance.private_cli.fixture.upgrade import require_probe_launches, write_probe_brief
from scripts.acceptance.private_cli.nested.observation import observe_task_store
from scripts.acceptance.private_cli.capture import run_captured_command
from scripts.acceptance.private_cli.commands import run_json
from scripts.acceptance.private_cli.leases.gate import LockedReleaseGate
from scripts.acceptance.private_cli.stop.scenario import default_stop_live_lease
from scripts.acceptance.private_cli.supervisor import (
    await_managed_lifetime_closure_until,
    shutdown_terminal_private_supervisor,
    wait_for_pueue_state,
)
from scripts.acceptance.private_cli.upgrade.recovery import _upgrade_task_operations


def _activate(installer, archive, fixture, lifetime, bin_dir, receipt, options=(), expected=(0,)):
    archive = archive.resolve(strict=True)
    lines = (archive.parent / "checksums.txt").read_text().splitlines()
    hashes = [fields[0] for line in lines if len(fields := line.split()) == 2 and fields[1] == archive.name]
    require(len(hashes) == 1, "expected one archive digest in the input manifest")
    return run_json(
        installer, lifetime.env,
        ["upgrade", "--root", str(fixture.state), "--channel", "shell", "--archive", str(archive),
         "--archive-sha256", hashes[0], "--install-dir", str(bin_dir), "--json", *options],
        timeout=120, receipt=receipt, expected=expected, capture_root=lifetime.capture_token, capture_response=True,
    )


def _queue(lifetime, action):
    command = [str(lifetime.delegate.parent / "pueue"), "--config", str(lifetime.private_config), action]
    if action == "pause":
        command.append("--wait")
    result = run_captured_command(command, lifetime.env, 15, capture_root=lifetime.capture_token)
    require(result.returncode == 0, "could not " + action + " the isolated acceptance queue")


def _wait_for_tasks(fixture, lifetime, receipts, upgrade, gate, active, queued):
    delegate = lifetime.delegate
    before = delegate.resolve(strict=True)
    ask = upgrade("ask", ("--ask",), (3,))
    manual = upgrade("manual", ("--tasks=manual",), (3,))
    require(ask.get("state") == manual.get("state") == "waiting" and ask.get("tasks") == "ask"
            and manual.get("tasks") == "manual" and before == delegate.resolve(strict=True),
            "unanswered consent or manual policy did not preserve service")
    kept = upgrade("kept-manual", ("--keep-tasks",), (3,))
    require(kept.get("state") == "waiting" and kept.get("tasks") == "manual"
            and kept.get("operation_id") == ask["operation_id"] and before == delegate.resolve(strict=True),
            "keeping tasks replaced the manual choice of the pending offer")
    operation = ask["operation_id"]
    busy = run_json(delegate, lifetime.env, ["--root", str(fixture.state), "upgrade", "--continue", "--json"],
                    expected=(3,), receipt=receipts / "manual-busy.json", capture_root=lifetime.capture_token)
    require(busy.get("state") == "waiting" and busy.get("operation_id") == operation,
            "manual continuation did not wait for active work")

    def draining():
        response = run_json(delegate, lifetime.env, ["--root", str(fixture.state), "supervisor", "status", "--json"],
                            capture_root=lifetime.capture_token)
        owner = response["supervisor_control"].get("upgrade", {})
        return owner.get("phase") == "draining" and owner.get("operation_id") == operation

    with ThreadPoolExecutor(max_workers=1) as workers:
        completion = workers.submit(upgrade, "wait", ("--tasks=wait",), (0,))
        try:
            wait_until(draining, timeout=25, description="exact wait fence")
            for _, lease in active:
                lease.assert_live()
            require(not completion.done() and before == delegate.resolve(strict=True),
                    "wait switched before tasks completed")
            wait_for_pueue_state(delegate.parent / "pueue", lifetime.private_config, lifetime.env,
                                 "delegate:" + queued["root_id"] + ":" + queued["task_id"], "Queued",
                                 capture_root=lifetime.capture_token)
        finally:
            gate.release()
            _queue(lifetime, "start")
        report = completion.result()
    require(report.get("state") == "ready" and not report.get("stop_requested")
            and report.get("tasks") == "wait" and report.get("operation_id") == operation,
            "wait lost its operation or cancelled work")
    return report


def _active_work(fixture, lifetime, receipts, dispatch, upgrade, wait):
    state = fixture.state
    brief = write_probe_brief(fixture.brief.with_name("blocked.md"), fixture.lease_nonce, wait=True)
    delegate = lifetime.delegate
    client = delegate.parent / "pueue"
    with ExitStack() as stack:
        gate = LockedReleaseGate.acquire(lifetime.gate)
        stack.callback(gate.release)
        active = []
        for index in range(2):
            response = dispatch(delegate, "running-" + str(index), brief)
            _, cohort, _ = default_stop_live_lease(
                client, lifetime.private_config, lifetime.env, state, response, fixture.waiter_directory,
                fixture.lease_nonce, capture_root=lifetime.capture_token,
            )
            stack.callback(cohort.close)
            active.append((response["task_id"], cohort))
        _queue(lifetime, "pause")
        stack.callback(_queue, lifetime, "start")
        queued = dispatch(delegate, "queued", brief)
        label = "delegate:" + queued["root_id"] + ":" + queued["task_id"]
        wait_for_pueue_state(client, lifetime.private_config, lifetime.env, label, "Queued",
                             capture_root=lifetime.capture_token)
        for _, lease in active:
            lease.assert_live()
        ids = [task_id for task_id, _ in active] + [queued["task_id"]]
        if wait:
            return ids, _wait_for_tasks(fixture, lifetime, receipts, upgrade, gate, active, queued)
        report = upgrade("update", (), (0,))
        require(report.get("state") == "ready" and report.get("tasks") == "cancel"
                and sorted(report.get("stop_requested", [])) == sorted(ids),
                "default activation did not stop the exact running and queued tasks")
        closure = await_managed_lifetime_closure_until(
            state, tuple(ids), time.monotonic() + 30, reader=lifetime.closure_reader,
        )
        require(closure["tasks"][queued["task_id"]]["disposition"] == "never-launched",
                "queued task was launched during cancellation")
        require_probe_launches(lifetime.gate, fixture.lease_nonce, *(closure["tasks"][i]["launches"] for i in ids[:2]))
        for task_id in ids:
            status = run_json(delegate, lifetime.env, ["--root", str(state), "status", task_id, "--json"],
                              receipt=receipts / (task_id + ".json"), capture_response=True,
                              capture_root=lifetime.capture_token)
            stopped = (status.get("status") == "cancelled_before_launch" if task_id == queued["task_id"]
                       else status.get("liveness") == "ended" and status.get("status") == "interrupted")
            require(status.get("task_id") == task_id and stopped, "incorrect cancellation outcome")
    return ids, report


def exercise(args, fixture, lifetime, receipts, run_receipt):
    pair, native_fixture = args.release_pair, args.native_fixture
    wait = args.scenario == "installation-wait"
    observer = {"native_fixture": str(native_fixture.resolve(strict=True))}

    def unlaunched(state, root, task):
        require(state == fixture.state and task in lifetime.attempted_task_ids,
                "queued proof identified a different installation")
        return observe_task_store(observer, lifetime.capture_token, state, root, task, "task-absence")

    def read_closure(state, ids):
        return validate_managed_lifetime_closure(state, ids, prove_unlaunched=unlaunched)

    lifetime.closure_reader = read_closure
    installer = fixture.upgraded_install / "delegate"
    bin_dir = Path(lifetime.env["HOME"]) / "bin"
    run_receipt.phase("installing_first_package")
    first = _activate(installer, pair[0], fixture, lifetime, bin_dir, receipts / "initial.json")
    delegate = bin_dir / "delegate"
    lifetime.delegate = delegate
    lifetime.upgraded_libexec = bin_dir
    initial = delegate.resolve(strict=True)
    evidence = {"tasks": [], "first_version": first["active_version"]}
    dispatch, collect = _upgrade_task_operations(
        attempted_task_ids=lifetime.attempted_task_ids, capture_root=lifetime.capture_token, delegate=delegate,
        env=lifetime.env, evidence=evidence, receipts=receipts, run_receipt=run_receipt,
        state=fixture.state, workspace=fixture.workspace, closure_reader=read_closure,
    )
    run_receipt.phase("activate_with_live_work")
    def upgrade(name, options, expected):
        return _activate(installer, pair[1], fixture, lifetime, bin_dir, receipts / (name + ".json"), options, expected)

    ids, report = _active_work(fixture, lifetime, receipts, dispatch, upgrade, wait)
    if wait:
        for task_id in ids:
            collect({"task_id": task_id}, task_id)
    require(initial != delegate.resolve(strict=True), "activation did not switch releases")
    run_receipt.phase("post_activation_dispatch")
    brief = write_probe_brief(fixture.brief.with_name("fresh.md"), fixture.lease_nonce)
    fresh = dispatch(delegate, "fresh", brief)
    closure = collect(fresh, "fresh")
    launched = [*(ids if wait else ids[:2]), fresh["task_id"]]
    require_probe_launches(lifetime.gate, fixture.lease_nonce, *(closure["tasks"][i]["launches"] for i in launched))
    shutdown_terminal_private_supervisor(
        delegate, bin_dir / "pueue", lifetime.private_config, lifetime.env,
        state=fixture.state, task_ids=tuple(lifetime.attempted_task_ids), capture_root=lifetime.capture_token,
        supervisor_cleanups=lifetime.supervisor_cleanups, disposal=lifetime.disposal,
        reader=lifetime.closure_reader, closed_roots=lifetime.closed_roots, observe=lifetime.primary_observer,
    )
    run_receipt.add_details(installation_upgrade={**evidence, "stopped": [] if wait else ids,
                            "active_version": report["active_version"], "fresh": fresh["task_id"]})
