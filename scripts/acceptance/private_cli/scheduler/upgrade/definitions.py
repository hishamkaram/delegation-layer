"""Own the exact schedule IDs registered before each create, through cleanup."""

from pathlib import Path
import uuid

from scripts.acceptance.evidence.validation import require
from scripts.acceptance.private_cli.scheduler.cases import SchedulerCase
from scripts.acceptance.private_cli.scheduler.occurrences import identity, json_object


def create_definition(case: SchedulerCase, name: str, *, held: bool = False, paused: bool = False,
                      failure_hook: Path | None = None) -> str:
    registered = uuid.uuid4().hex
    # Register all possible definitions before a possibly-sent create. Cleanup
    # disables them through the same generation-selected CLI.
    case.upgrade_definitions.append(registered)
    brief = case.brief(held=held, controlled_failure=False) if held else case.fixture.brief
    hook_arguments = [] if failure_hook is None else ["--failure-hook", str(failure_hook), "--failure-threshold", "1"]
    response = case.command("create-" + name, [
        "schedule", "create", "--id", registered, "--provider", "pi:json", "--cron", "* * * * *",
        "--timezone", "UTC", "--brief", str(brief), "--cwd", str(case.fixture.workspace),
        "--permission", "read-only", "--budget", "4m",
    ] + hook_arguments, (0, 3))
    root_id = identity(response.get("root_id"))
    require(not case.root_id or case.root_id == root_id, "upgrade definitions changed root identity")
    case.root_id = root_id
    shown = json_object(response.get("schedule"))
    require(shown.get("id") == registered, "upgrade create changed registered definition ID")
    if paused:
        case.command("pause-" + name, ["schedule", "pause", registered])
    return registered


def delete_definitions(case: SchedulerCase) -> None:
    if not case.root_id:
        return
    response = case.command("cleanup-list", ["schedule", "list"])
    listed = response.get("schedules")
    if not isinstance(listed, list):
        raise RuntimeError("upgrade cleanup cannot inventory definitions")
    known = set(case.upgrade_definitions)
    for row in listed:
        definition = json_object(row)
        schedule_id = identity(definition.get("id"))
        require(schedule_id in known, "upgrade fixture contains an unowned definition")
        if definition.get("state") != "deleted":
            case.command("cleanup-delete", ["schedule", "delete", schedule_id])
