"""Default-group evidence for native acceptance using an external supervisor."""

from scripts.acceptance.evidence.validation import AcceptanceFailure, require


def _implicit_default(default: object) -> bool:
    return (isinstance(default, dict) and default.get("status") == "Running" and
            type(default.get("parallel_tasks")) is int and
            default.get("parallel_tasks") == 1)


def empty_private_queue(status: dict[str, object]) -> bool:
    tasks = status.get("tasks")
    groups = status.get("groups")
    if not isinstance(tasks, dict) or not isinstance(groups, dict) or tasks:
        return False
    if not groups:
        return True
    # Pueue may expose its implicit default group even when no task has
    # ever been admitted. Any named group is durable supervisor work and
    # therefore makes this static-refusal oracle inapplicable.
    if set(groups) != {"default"}:
        return False
    default = groups["default"]
    return _implicit_default(default)


def require_terminal_default_group(status: dict[str, object]) -> None:
    groups = status.get("groups")
    if not isinstance(groups, dict):
        raise AcceptanceFailure("private queue groups object is absent")
    default = groups.get("default")
    require(_implicit_default(default),
            "default supervisor group is not running at parallelism one")
