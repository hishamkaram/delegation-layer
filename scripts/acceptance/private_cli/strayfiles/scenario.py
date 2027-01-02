"""Run public commands on a used state root that holds files of other programs."""

from contextlib import contextmanager
from pathlib import Path

from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.directories.policy import require
from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.private_cli.commands import run_json

STRAY_NAME = ".DS_Store"
STRAY_BODY = b"written by another program\n"
BAD_ENTRY = "tasks/unexpected"


def prove_stray_files_ignored(*, delegate, env, state, task_ids, receipts, capture_root):
    """Compare the public replies of one used root before and after foreign files appear in it.

    The upgrade preparation runs last: the root keeps its installation grant, so
    the caller may only close the supervisor afterwards.
    """
    def observe(label):
        return observe_used_root(delegate, env, state, task_ids, receipts, label, capture_root=capture_root)

    healthy = observe("before")
    require_healthy(healthy)
    planted = plant_stray_files(state)
    try:
        observed = observe("after")
        changed = sorted(name for name in healthy if observed[name] != healthy[name])
        require(not changed, "files of another program changed public replies: " + ", ".join(changed))
        with unexpected_entry(state):
            require_entry_named(observe("refused"), state)
        phase = prepare_upgrade(delegate, env, state, receipts, capture_root=capture_root)
        require_waiting(observe("prepared"))
        with unexpected_entry(state):
            require_entry_named(observe("prepared-refused"), state)
        require(stray_identities(planted) == planted, "Delegate changed a file it did not write")
    finally:
        for path in planted:
            path.unlink(missing_ok=True)
    return {"planted_files": len(planted), "compared_replies": sorted(healthy), "refused_entry": BAD_ENTRY,
            "prepared_upgrade_phase": phase}


@contextmanager
def unexpected_entry(state):
    """Hold one folder that is not a task where only tasks belong."""
    entry = Path(state) / BAD_ENTRY
    owner = DirectoryOwner()
    try:
        owner.create("folder that is not a task", entry, entry.parent)
        yield
        require(not any(entry.iterdir()), "Delegate wrote into a folder that is not a task")
    finally:
        owner.rollback()


def plant_stray_files(state):
    """Put one file with the macOS Finder name in every folder below the root."""
    folders = [Path(state), *(path for path in sorted(Path(state).rglob("*"))
                              if path.is_dir() and not path.is_symlink())]
    planted = [folder / STRAY_NAME for folder in folders]
    for path in planted:
        path.write_bytes(STRAY_BODY)
    return stray_identities(planted)


def stray_identities(paths):
    """Observe each file itself; a removed one fails here as a missing path."""
    identities = {}
    for path in paths:
        info = path.lstat()
        identities[path] = (info.st_ino, info.st_mode, info.st_size, info.st_mtime_ns, path.read_bytes())
    return identities


def observe_used_root(delegate, env, state, task_ids, receipts, label, *, capture_root):
    """Keep only the reply fields that a file of another program must not change."""
    commands = {"supervisor-status": ["supervisor", "status"], "doctor": ["doctor"],
                "prune-preview": ["tasks", "prune", "--older-than", "30d"]}
    for name, task_id in task_ids.items():
        commands["status-" + name] = ["status", task_id]
        commands["collect-" + name] = ["collect", task_id, "--watch", "1s"]
    replies = {}
    for name, arguments in commands.items():
        receipt = Path(receipts) / ("stray-%s-%s.json" % (label, name))
        response = run_json(delegate, env, ["--root", str(state), *arguments, "--json"], expected=(0, 1, 2, 3, 4),
                            receipt=receipt, phase="default-stop-stray-files", capture_root=capture_root,
                            capture_response=True)
        control = response.get("supervisor_control") or {}
        replies[name] = {
            "exit_code": read_json(receipt)["exit_code"],
            "error": response.get("error"),
            "issues": response.get("issues"),
            "status": response.get("status"),
            "liveness": response.get("liveness"),
            "failure": response.get("failure"),
            "continuation": response.get("continuation"),
            "supervisor": {key: control.get(key) for key in
                           ("state", "active_work", "migration_readiness", "first_blocker", "next_action")},
            "prune": {key: (response.get("prune") or {}).get(key) for key in ("counts", "refusals", "complete")},
        }
    return replies


def require_healthy(replies):
    """Anchor the comparison, so two equally broken observations cannot pass."""
    status = replies["supervisor-status"]
    require(status["exit_code"] == 0 and status["supervisor"] == {
        "state": "ready", "active_work": "none", "migration_readiness": "clear", "first_blocker": None,
        "next_action": "none"}, "the used root was not ready before the comparison")
    require(replies["doctor"]["exit_code"] == 0 and replies["doctor"]["issues"] == [],
            "doctor reported an issue before the comparison")
    require(replies["prune-preview"]["exit_code"] == 0 and replies["prune-preview"]["prune"]["complete"] is True,
            "prune preview did not complete before the comparison")
    user, budget, silence = (replies["status-" + name] for name in ("user", "budget", "silence"))
    require((user["status"], user["liveness"]) == ("interrupted", "ended"), "the cancelled task was not ended")
    require((budget["status"], budget["liveness"]) == ("timed_out", "ended"), "the timed out task was not ended")
    require(silence["status"] == "idle_timed_out" and silence["continuation"]["resumable"] is True,
            "the silent task could not be continued")


def require_waiting(replies):
    """The prepared upgrade waits for its installation, and the foreign files do not show."""
    status = replies["supervisor-status"]
    require(status["exit_code"] == 0 and status["supervisor"]["next_action"] == "install_then_complete_upgrade",
            "files of another program hid the prepared upgrade")


def require_entry_named(replies, state):
    """An entry that may be hidden work still stops the checks, and both of them say which one it is."""
    status, doctor = replies["supervisor-status"], replies["doctor"]
    require(status["exit_code"] == 1 and status["supervisor"]["first_blocker"] == {
        "kind": "root", "entry": BAD_ENTRY, "reason_code": "state_entry_unexpected", "next_action": "check_root"},
        "supervisor status did not name the entry that stopped it")
    require(doctor["exit_code"] == 2 and [(issue["area"], issue["code"]) for issue in doctor["issues"]] == [
        ("root", "state_entry_unexpected")] and BAD_ENTRY in doctor["issues"][0]["next_step"],
        "doctor did not name the entry that stops supervisor commands")
    for name in ("supervisor-status", "prune-preview"):
        require(str(state) not in (replies[name]["error"] or ""), "a refusal exposed the state root path")
    require(BAD_ENTRY in replies["prune-preview"]["error"], "prune did not name the entry that stopped it")


def prepare_upgrade(delegate, env, state, receipts, *, capture_root):
    receipt = Path(receipts) / "stray-prepare-upgrade.json"
    response = run_json(delegate, env, ["--root", str(state), "supervisor", "ensure-owner", "--prepare-upgrade", "--json"],
                        receipt=receipt, phase="default-stop-stray-files", capture_root=capture_root,
                        capture_response=True)
    control = response.get("supervisor_control") or {}
    phase = (control.get("upgrade") or {}).get("phase")
    require(phase == "awaiting_installation" and control.get("next_action") == "install_then_complete_upgrade",
            "files of another program blocked the upgrade preparation")
    return phase
