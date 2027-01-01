"""Live control: `continue` changes a task's mode without losing its conversation.

One chain runs ordinary, interactive, inherited and ordinary turns. Only the
first brief contains a random word, and its answer never repeats it, so a later
turn can return the word only from the provider's own conversation.
"""

from __future__ import annotations

from collections.abc import Mapping
from dataclasses import dataclass
import secrets

from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.evidence.validation import AcceptanceFailure, require
from scripts.acceptance.native.constants import CANONICAL_TASK_BUDGET, TASK_BUDGET
from scripts.acceptance.native.fixtures import require_same_session, verify_read_only_answer
from scripts.acceptance.native.workspace import workspace_snapshot
from scripts.acceptance.paths.operations import write_bytes
from scripts.acceptance.tasks.publication import read_outcome_payload

SCENARIO = "mode-switch"
# Every permission mode in which the provider offers both interaction modes.
PERMISSIONS = {
    "antigravity:print": frozenset({"read-only", "workspace-write"}),
    "ccr:print": frozenset({"read-only", "workspace-write"}),
    "claude:print": frozenset({"read-only", "workspace-write"}),
    "codex:exec": frozenset({"read-only", "workspace-write", "unrestricted"}),
    "opencode:run": frozenset({"read-only", "workspace-write"}),
    "pi:json": frozenset({"read-only", "workspace-write"}),
}
FIRST_ANSWER = "DELEGATION_LIVE_NOTED"


@dataclass(frozen=True)
class Turn:
    name: str
    flag: str | None
    mode: str


TURNS = (
    Turn("ordinary-first", "--interactive=false", "ordinary"),
    Turn("to-interactive", "--interactive", "interactive"),
    Turn("inherited", None, "interactive"),
    Turn("to-ordinary", "--interactive=false", "ordinary"),
)


def supports(provider: str, permission: str) -> bool:
    return permission in PERMISSIONS.get(provider, frozenset())


def flags(name: str) -> list[object]:
    """Return the mode flag one turn passes; an inherited turn passes none."""
    flag = next(turn.flag for turn in TURNS if turn.name == name)
    return [] if flag is None else [flag]


def write_brief(owner, turn: Turn, word: str):
    path = owner.briefs / f"{turn.name}.txt"
    if turn is TURNS[0]:
        text = (f"Remember this exact word for later in our conversation: {word}\n"
                f"Reply with exactly `{FIRST_ANSWER}` and do not repeat the word. ")
    else:
        text = ("What exact word did I ask you to remember at the start of this conversation? "
                "Reply with only that word. ")
    write_bytes(path, (text + "Do not use any tools and do not read or write any files.\n").encode())
    return path


def verify_mode(turn: Turn, response: Mapping[str, object], record: Mapping[str, object]) -> None:
    """Require the response and the immutable request to name the turn's mode."""
    require(response.get("interaction_mode") == turn.mode,
            f"{turn.name} response does not name {turn.mode} mode")
    requested = record.get("requested_config")
    if not isinstance(requested, dict):
        raise AcceptanceFailure(f"{turn.name} request has no configuration")
    # Delegate omits a false value, so an absent field is the ordinary mode.
    require(requested.get("interactive", False) is (turn.mode == "interactive"),
            f"{turn.name} did not save {turn.mode} mode")


def _run_turn(owner, turn: Turn, word: str, previous: tuple[str, str] | None) -> tuple[str, str]:
    brief = write_brief(owner, turn, word)
    if previous is None:
        task_id, command = owner.dispatch(turn.name, brief), "dispatch"
    else:
        task_id, command = owner.continue_public(turn.name, brief, previous[0]), "continue"
    owner.wait_done(turn.name, task_id)
    owner.collect(turn.name + "-collect", task_id)
    predecessor, prior_session = previous or (None, None)
    owner.task_binding(task_id, predecessor, prior_session)
    record = owner.records[turn.name + "-collect"]
    verify_mode(turn, read_json(owner.output / f"{turn.name}-{command}.json"),
                read_json(record["directory"] / "task.json"))
    verify_read_only_answer(read_outcome_payload(record["directory"], record["outcome"]),
                            FIRST_ANSWER if previous is None else word, turn.name)
    session = owner.session_ref(task_id)
    if prior_session is not None:
        require_same_session(prior_session, session)
    return task_id, session


def run(owner) -> int:
    before = workspace_snapshot(owner.workspace)
    word = "word-" + secrets.token_hex(8)
    tasks: dict[str, str] = {}
    sessions: dict[str, str] = {}
    previous: tuple[str, str] | None = None
    for turn in TURNS:
        previous = _run_turn(owner, turn, word, previous)
        tasks[turn.name], sessions[turn.name] = previous
    require(workspace_snapshot(owner.workspace) == before, "mode-switch control changed the workspace")
    names = tuple(turn.name for turn in TURNS)
    owner.replay({name: owner.records[name + "-collect"] for name in names}, names=names)
    owner.shutdown()
    owner.success_receipt = {
        "gate": "acceptance-native", "status": "passed", "provider": owner.provider,
        "mode": owner.mode, "scenario": owner.scenario,
        "task_budget": TASK_BUDGET, "canonical_task_budget": CANONICAL_TASK_BUDGET,
        "requested_model": getattr(owner.args, "model", None),
        "requested_effort": getattr(owner.args, "effort", None),
        **owner.provider_runtime_receipt(),
        "tasks": tasks,
        "provider_sessions": sessions,
        "interaction_modes": {turn.name: turn.mode for turn in TURNS},
        "provider_launches": len(TURNS), "replay_launches": 0,
        "credentials_in_receipt": False,
        **owner.lifecycle_receipt(),
    }
    return 0
