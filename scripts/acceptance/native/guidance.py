"""Live control: guidance sent to a running Codex turn is proved read, and no answer is lost.

One task is guided while its command runs and one while its final text streams.
The oracle reads Codex's own sealed stream: the message counts as read only
where Codex returned it, and the expected answers are the ones Codex completed.
Whether the model followed the guidance is not tested.
"""

from __future__ import annotations

from collections.abc import Mapping, Sequence
from dataclasses import dataclass
import json
from pathlib import Path
import secrets
import time

from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.evidence.records import parse_json_output
from scripts.acceptance.evidence.validation import AcceptanceFailure, require
from scripts.acceptance.native.constants import CANONICAL_TASK_BUDGET, MAX_RAW_BYTES, TASK_BUDGET, WATCH_SECONDS
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.permissions import sealed_events
from scripts.acceptance.native.workspace import workspace_snapshot
from scripts.acceptance.paths.operations import write_bytes
from scripts.acceptance.tasks.publication import read_outcome_payload

SCENARIO = "guidance"
GUIDANCE = "Also mention the word `lighthouse` once in your reply.\n"
POLL_SECONDS = 0.02
MARKED_PHASES = ("final_answer", "partial_answer")

Event = Mapping[str, object]


@dataclass(frozen=True)
class Moment:
    name: str
    brief: str


COMMAND = Moment("during-command", (
    "Run exactly one shell command: `sleep 12`. Wait for it to finish, then reply with one short sentence. "
    "Do not run any other command and do not read or write any files.\n"))
FINAL_TEXT = Moment("during-final-text", (
    "Without using any tools, write about 400 words on how rivers shape valleys. "
    "Start directly with the text and do not send any progress message.\n"))
MOMENTS = (COMMAND, FINAL_TEXT)


def _params(event: Event) -> Mapping[str, object]:
    params = event.get("params")
    return params if isinstance(params, dict) else {}


def _item(event: Event, method: str, kind: str) -> Mapping[str, object] | None:
    """Return the event's item when it is this kind at this point of its life."""
    item = _params(event).get("item")
    return item if event.get("method") == method and isinstance(item, dict) and item.get("type") == kind else None


def is_open(moment: Moment, events: Sequence[Event]) -> bool:
    """Report whether the turn is inside the moment after these events."""
    if any(event.get("method") == "turn/completed" for event in events):
        return False
    if moment == COMMAND:
        kind, started = "commandExecution", {
            item.get("id") for event in events if (item := _item(event, "item/started", "commandExecution"))}
    else:
        final = {item.get("id") for event in events if (item := _item(event, "item/started", "agentMessage"))
                 and item.get("phase") == "final_answer"}
        kind, started = "agentMessage", final & {
            _params(event).get("itemId") for event in events if event.get("method") == "item/agentMessage/delta"}
    return bool(started - {item.get("id") for event in events if (item := _item(event, "item/completed", kind))})


def live_events(path: Path) -> list[dict[str, object]]:
    """Read the complete lines Codex has written so far."""
    if not path.is_file():
        return []
    with path.open("rb") as stream:
        data = stream.read(MAX_RAW_BYTES)
    events: list[dict[str, object]] = []
    for line in data.split(b"\n")[:-1]:
        try:
            event = json.loads(line)
        except ValueError as error:
            raise AcceptanceFailure("live Codex stream is malformed") from error
        if isinstance(event, dict):
            events.append(event)
    return events


def _wait_until_open(owner, moment: Moment, task_id: str) -> None:
    path = owner.state / "tasks" / task_id / "raw" / "stdout"
    deadline = time.monotonic() + WATCH_SECONDS
    while time.monotonic() < deadline:
        events = live_events(path)
        if is_open(moment, events):
            return
        if any(event.get("method") == "turn/completed" for event in events):
            raise BlockedFailure(f"the model finished before {moment.name}; nothing was proved")
        time.sleep(POLL_SECONDS)
    raise AcceptanceFailure(f"{moment.name} was not observed in time")


def _steer(owner, moment: Moment, task_id: str) -> str:
    message_id = secrets.token_hex(16)
    path = owner.briefs / f"{moment.name}-guidance.txt"
    write_bytes(path, GUIDANCE.encode())
    name = f"{moment.name}-steer"
    argv: list[object] = [*owner.task_command_prefix(), "steer", task_id, "--brief", path, "--id", message_id, "--json"]
    response = parse_json_output(owner.direct(name, argv, expected=0, timeout=45), name)
    delivery = response.get("delivery")
    require(isinstance(delivery, dict) and delivery.get("message_id") == message_id,
            f"{name} was not durably queued")
    return message_id


def expected_answers(events: Sequence[Event], message_id: str) -> list[str]:
    """Return the last answer Codex completed before and after it returned the message.

    The turn's last message counts even when Codex did not mark it. Before the
    return, unmarked text that another message follows can be progress or an
    answer, so such a run cannot prove that every answer was kept. Only empty
    text loses nothing; whether other text is blank is the product's decision,
    which this check must not repeat.
    """
    before: Mapping[str, object] | None = None
    after: Mapping[str, object] | None = None
    returned = False
    for event in events:
        if (user := _item(event, "item/completed", "userMessage")) and user.get("clientId") == message_id:
            returned = True
        agent = _item(event, "item/completed", "agentMessage")
        if agent and agent.get("phase") != "commentary":
            before, after = (before, agent) if returned else (agent, after)
    texts = [str(item["text"]) for item in (before, after) if item and isinstance(item.get("text"), str)]
    require(len(texts) == sum(item is not None for item in (before, after)), "a completed Codex message has no text")
    if before and after and before.get("phase") not in MARKED_PHASES:
        if texts[0]:
            raise BlockedFailure("Codex did not say whether its text before the guidance was an answer; nothing was proved")
        return texts[1:]
    return texts


def verify_read(moment: Moment, events: Sequence[Event], message_id: str) -> dict[str, object]:
    """Require Codex to have accepted the message inside the moment and returned it once."""
    accepted = [index for index, event in enumerate(events) if event.get("id") == f"delegate-steer-{message_id}"]
    returned = [index for index, event in enumerate(events)
                if (item := _item(event, "item/completed", "userMessage")) and item.get("clientId") == message_id]
    require(len(accepted) == 1 and isinstance(events[accepted[0]].get("result"), dict),
            f"{moment.name}: Codex did not accept the guidance")
    if not is_open(moment, events[:accepted[0]]):
        raise BlockedFailure(f"the guidance arrived after {moment.name}; nothing was proved")
    require(len(returned) == 1, f"{moment.name}: Codex did not return the guidance exactly once")
    return {"accepted_event": accepted[0] + 1, "returned_event": returned[0] + 1}


def verify_delivery(moment: Moment, observed: Sequence[Event], message_id: str) -> None:
    """Require the journal to record the attempt before one final acknowledgement.

    Codex can return the message before the writer reports the send, so the
    journal may go from ``unknown`` straight to ``acknowledged``.
    """
    states = [delivery.get("state") for event in observed
              if isinstance(delivery := event.get("delivery"), dict) and delivery.get("message_id") == message_id]
    require(states.count("acknowledged") == 1 and states[-1:] == ["acknowledged"] and "unknown" in states,
            f"{moment.name}: delivery states are {states}")


def verify_answers(moment: Moment, payload: bytes, answers: Sequence[str]) -> None:
    """Require every completed answer in the result: one exactly, several in order."""
    require(bool(answers), f"{moment.name}: Codex completed no final answer")
    if len(answers) == 1:
        require(payload == answers[0].encode(), f"{moment.name}: the single answer is not byte-exact")
        return
    position = 0
    for origin, answer in zip(("caller", "guidance"), answers, strict=True):
        body = answer.encode()
        section = f"origin={origin} bytes={len(body)}]\n".encode() + body + b"\n"
        found = payload.find(section, position)
        require(found >= 0, f"{moment.name}: the {origin} answer is missing or out of order")
        position = found + len(section)


def _run_moment(owner, moment: Moment) -> tuple[str, str, dict[str, object]]:
    brief = owner.briefs / f"{moment.name}.txt"
    write_bytes(brief, moment.brief.encode())
    task_id = owner.dispatch(moment.name, brief)
    _wait_until_open(owner, moment, task_id)
    message_id = _steer(owner, moment, task_id)
    _, _, observed = owner.wait_for_interaction(task_id)
    owner.wait_done(moment.name, task_id)
    owner.collect(moment.name + "-collect", task_id)
    owner.task_binding(task_id)
    record = owner.records[moment.name + "-collect"]
    events = sealed_events(record["directory"], read_json(record["directory"] / "provider.exit"))
    receipt = verify_read(moment, events, message_id)
    verify_delivery(moment, observed, message_id)
    answers = expected_answers(events, message_id)
    verify_answers(moment, read_outcome_payload(record["directory"], record["outcome"]), answers)
    require(bool(record["outcome"].get("usage")), f"{moment.name}: the result has no usage")
    return task_id, owner.session_ref(task_id), {**receipt, "message_id": message_id, "answers": len(answers)}


def run(owner) -> int:
    before = workspace_snapshot(owner.workspace)
    tasks: dict[str, str] = {}
    sessions: dict[str, str] = {}
    guidance: dict[str, dict[str, object]] = {}
    for moment in MOMENTS:
        tasks[moment.name], sessions[moment.name], guidance[moment.name] = _run_moment(owner, moment)
    require(workspace_snapshot(owner.workspace) == before, "guidance control changed the workspace")
    names = tuple(moment.name for moment in MOMENTS)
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
        "guidance": guidance,
        "provider_launches": len(MOMENTS), "replay_launches": 0,
        "credentials_in_receipt": False,
        **owner.lifecycle_receipt(),
    }
    return 0
