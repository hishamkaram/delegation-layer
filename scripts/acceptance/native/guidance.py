"""Live control: guidance reaches Pi while a tool runs and while it writes its answer.

The brief never contains the word that the guidance asks for, so only delivered
guidance can put the word into the result. Pi's own sealed output shows what Pi
was doing when it accepted the guidance.
"""

from __future__ import annotations

from collections.abc import Mapping, Sequence
from dataclasses import dataclass
import json
from pathlib import Path
import re
import secrets
import time

from scripts.acceptance.evidence.files import read_json, write_json
from scripts.acceptance.evidence.records import parse_json_output
from scripts.acceptance.evidence.validation import AcceptanceFailure, require
from scripts.acceptance.native.constants import CANONICAL_TASK_BUDGET, TASK_BUDGET, WATCH_SECONDS
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.permissions import sealed_events
from scripts.acceptance.native.workspace import workspace_snapshot
from scripts.acceptance.paths.operations import write_bytes
from scripts.acceptance.tasks.publication import read_outcome_payload

SCENARIO = "guidance"
TOOL, TEXT = "tool", "text"
SECTION = re.compile(rb"^\[delegate response result_index=(\d+) origin=(\w+) bytes=(\d+)\]\n", re.MULTILINE)


@dataclass(frozen=True)
class Case:
    name: str
    activity: str
    brief: str
    origins: tuple[str, ...]


CASES = (
    Case("during-tool", TOOL,
         "Run the shell command `sleep 20` exactly once and wait until it ends. Then reply with exactly "
         "`UNGUIDED`. Do not read or write any files.\n", ("caller",)),
    Case("during-text", TEXT,
         "Without using any tools, write a plain essay of about 700 words about the history of lighthouses. "
         "Write the essay directly as your reply.\n", ("caller", "guidance")),
)


def supports(provider: str, permission: str) -> bool:
    # Pi has a shell tool only when it may write.
    return provider == "pi:json" and permission == "workspace-write"


def activity(events: Sequence[Mapping[str, object]]) -> str | None:
    """Name what Pi is doing after these events: running a tool, writing text, or neither."""
    tools: set[object] = set()
    writing = False
    for event in events:
        kind = event.get("type")
        if kind == "tool_execution_start":
            tools.add(event.get("toolCallId"))
        elif kind == "tool_execution_end":
            tools.discard(event.get("toolCallId"))
        elif kind == "message_update":
            update = event.get("assistantMessageEvent")
            writing = writing or (isinstance(update, dict) and update.get("type") == "text_delta")
        elif kind == "message_end":
            writing = False
    return TOOL if tools else TEXT if writing else None


def accepted_during(events: Sequence[Mapping[str, object]], message_id: str) -> str | None:
    """Name what Pi was doing when it accepted the message."""
    for index, event in enumerate(events):
        if event.get("type") == "response" and event.get("id") == f"delegate-steer-{message_id}":
            require(event.get("success") is True, "Pi refused the guidance")
            return activity(events[:index])
    raise AcceptanceFailure("Pi never answered the guidance")


def answers(payload: bytes) -> list[tuple[str, bytes]]:
    """Split a result into its answers and their origins; a plain result is one caller answer."""
    if not payload.startswith(b"[delegate responses v1]\n"):
        return [("caller", payload)]
    found = []
    for index, match in enumerate(SECTION.finditer(payload)):
        size = int(match[3])
        require(int(match[1]) == index, "result sections are out of order")
        found.append((match[2].decode(), payload[match.end():match.end() + size]))
    return found


def verify_answers(case: Case, payload: bytes, word: str) -> None:
    found = answers(payload)
    require(tuple(origin for origin, _ in found) == case.origins,
            f"{case.name} result has the wrong answers: {[origin for origin, _ in found]}")
    require(found[-1][1].strip() == word.encode(), f"{case.name} final answer does not follow the guidance")


def _complete_events(path: Path) -> list[dict[str, object]]:
    try:
        data = path.read_bytes()
    except FileNotFoundError:
        return []
    return [json.loads(line) for line in data[:data.rfind(b"\n") + 1].splitlines() if line.strip()]


def _wait_for_activity(owner, case: Case, task_id: str) -> None:
    stdout = owner.state / "tasks" / task_id / "raw" / "stdout"
    deadline = time.monotonic() + WATCH_SECONDS
    while time.monotonic() < deadline:
        events = _complete_events(stdout)
        if activity(events) == case.activity:
            return
        if any(event.get("type") == "agent_settled" for event in events):
            raise BlockedFailure(f"{case.name}: Pi finished before the guidance could be sent; nothing was proved")
        time.sleep(0.1)
    raise BlockedFailure(f"{case.name}: Pi never reached the wanted activity; nothing was proved")


def _steer(owner, case: Case, task_id: str, word: str) -> str:
    message_id = secrets.token_hex(16)
    guidance = owner.briefs / f"{case.name}-guidance.txt"
    write_bytes(guidance, f"Change of plan: ignore the earlier reply format. Reply with exactly `{word}` "
                          "and nothing else. Use no tools.\n".encode())
    argv = [*owner.task_command_prefix(), "steer", task_id, "--brief", guidance, "--id", message_id, "--json"]
    response = parse_json_output(owner.direct(f"{case.name}-steer", argv, expected=0, timeout=45), case.name)
    write_json(owner.output / f"{case.name}-steer.json", response)
    return message_id


def _run_case(owner, case: Case) -> dict[str, object]:
    word = "guided-" + secrets.token_hex(8)
    brief = owner.briefs / f"{case.name}.txt"
    write_bytes(brief, case.brief.encode())
    task_id = owner.dispatch(case.name, brief)
    _wait_for_activity(owner, case, task_id)
    message_id = _steer(owner, case, task_id, word)
    state, _, _ = owner.wait_for_interaction(task_id)
    deliveries = state.get("deliveries")
    require(isinstance(deliveries, list) and
            [(item.get("message_id"), item.get("state")) for item in deliveries] == [(message_id, "acknowledged")],
            f"{case.name} guidance was not acknowledged")
    owner.wait_done(case.name, task_id)
    owner.collect(case.name + "-collect", task_id)
    owner.task_binding(task_id)
    record = owner.records[case.name + "-collect"]
    events = sealed_events(record["directory"], read_json(record["directory"] / "provider.exit"))
    moment = accepted_during(events, message_id)
    if moment != case.activity:
        raise BlockedFailure(f"{case.name}: Pi accepted the guidance during {moment}; nothing was proved")
    verify_answers(case, read_outcome_payload(record["directory"], record["outcome"]), word)
    return {"task_id": task_id, "session": owner.session_ref(task_id), "accepted_during": moment,
            "delivery": "acknowledged", "origins": list(case.origins)}


def run(owner) -> int:
    before = workspace_snapshot(owner.workspace)
    results = {case.name: _run_case(owner, case) for case in CASES}
    require(workspace_snapshot(owner.workspace) == before, "guidance control changed the workspace")
    names = tuple(results)
    owner.replay({name: owner.records[name + "-collect"] for name in names}, names=names)
    owner.shutdown()
    owner.success_receipt = {
        "gate": "acceptance-native", "status": "passed", "provider": owner.provider,
        "mode": owner.mode, "scenario": owner.scenario,
        "task_budget": TASK_BUDGET, "canonical_task_budget": CANONICAL_TASK_BUDGET,
        "requested_model": getattr(owner.args, "model", None),
        "requested_effort": getattr(owner.args, "effort", None),
        **owner.provider_runtime_receipt(),
        "tasks": {name: result["task_id"] for name, result in results.items()},
        "provider_sessions": {name: result["session"] for name, result in results.items()},
        "guidance": results,
        "provider_launches": len(CASES), "replay_launches": 0,
        "credentials_in_receipt": False,
        **owner.lifecycle_receipt(),
    }
    return 0
