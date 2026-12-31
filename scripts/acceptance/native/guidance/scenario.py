"""Live control: guidance sent to a running turn is proved read, and no answer is lost.

Each task is guided at one moment of its turn. The provider's own sealed stream
shows what it was doing when it accepted the message; how, is in its oracle.
"""

from __future__ import annotations

from collections.abc import Mapping, Sequence
import json
from pathlib import Path
import secrets
import time

from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.evidence.records import parse_json_output
from scripts.acceptance.evidence.validation import AcceptanceFailure, require
from scripts.acceptance.native.constants import CANONICAL_TASK_BUDGET, MAX_RAW_BYTES, TASK_BUDGET, WATCH_SECONDS
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.guidance import codex, pi
from scripts.acceptance.native.guidance.control import Control, Event, Evidence, Moment
from scripts.acceptance.native.permissions import sealed_events
from scripts.acceptance.native.workspace import workspace_snapshot
from scripts.acceptance.paths.operations import write_bytes
from scripts.acceptance.tasks.publication import read_outcome_payload

SCENARIO = "guidance"
POLL_SECONDS = 0.02
CONTROLS = {"codex:exec": codex.CONTROL, "pi:json": pi.CONTROL}
REQUIREMENT = "guidance scenario requires " + " or ".join(
    f"{provider} {control.permission}" for provider, control in CONTROLS.items())


def supports(provider: str, permission: str) -> bool:
    return provider in CONTROLS and CONTROLS[provider].permission == permission


def live_events(path: Path) -> list[dict[str, object]]:
    """Read the complete lines the provider has written so far."""
    if not path.is_file():
        return []
    with path.open("rb") as stream:
        data = stream.read(MAX_RAW_BYTES)
    events: list[dict[str, object]] = []
    for line in data.split(b"\n")[:-1]:
        try:
            event = json.loads(line)
        except ValueError as error:
            raise AcceptanceFailure("live provider stream is malformed") from error
        if isinstance(event, dict):
            events.append(event)
    return events


def _wait_until_open(owner, control: Control, moment: Moment, task_id: str) -> None:
    path = owner.state / "tasks" / task_id / "raw" / "stdout"
    deadline = time.monotonic() + WATCH_SECONDS
    while time.monotonic() < deadline:
        events = live_events(path)
        if control.is_open(moment, events):
            return
        if control.is_over(events):
            raise BlockedFailure(f"the model finished before {moment.name}; nothing was proved")
        time.sleep(POLL_SECONDS)
    raise AcceptanceFailure(f"{moment.name} was not observed in time")


def _steer(owner, moment: Moment, task_id: str, text: str) -> str:
    message_id = secrets.token_hex(16)
    path = owner.briefs / f"{moment.name}-guidance.txt"
    write_bytes(path, text.encode())
    name = f"{moment.name}-steer"
    argv: list[object] = [*owner.task_command_prefix(), "steer", task_id, "--brief", path, "--id", message_id, "--json"]
    response = parse_json_output(owner.direct(name, argv, expected=0, timeout=45), name)
    delivery = response.get("delivery")
    require(isinstance(delivery, dict) and delivery.get("message_id") == message_id,
            f"{name} was not durably queued")
    return message_id


def verify_delivery(moment: Moment, state: Mapping[str, object], observed: Sequence[Event], message_id: str) -> None:
    """Require the message to be the only delivery, attempted before one final acknowledgement.

    The provider can confirm the message before the writer reports the send, so the
    journal may go from ``unknown`` straight to ``acknowledged``.
    """
    deliveries = state.get("deliveries")
    require(isinstance(deliveries, list) and
            [(item.get("message_id"), item.get("state")) for item in deliveries] == [(message_id, "acknowledged")],
            f"{moment.name}: the task did not end with this one acknowledged delivery")
    states = [delivery.get("state") for event in observed
              if isinstance(delivery := event.get("delivery"), dict) and delivery.get("message_id") == message_id]
    require(states.count("acknowledged") == 1 and states[-1:] == ["acknowledged"] and "unknown" in states,
            f"{moment.name}: delivery states are {states}")


def _run_moment(owner, control: Control, moment: Moment) -> tuple[str, str, dict[str, object]]:
    word = "guided-" + secrets.token_hex(8)
    brief = owner.briefs / f"{moment.name}.txt"
    write_bytes(brief, moment.brief.encode())
    task_id = owner.dispatch(moment.name, brief)
    _wait_until_open(owner, control, moment, task_id)
    message_id = _steer(owner, moment, task_id, control.guidance.format(word=word))
    state, _, observed = owner.wait_for_interaction(task_id)
    owner.wait_done(moment.name, task_id)
    owner.collect(moment.name + "-collect", task_id)
    owner.task_binding(task_id)
    record = owner.records[moment.name + "-collect"]
    receipt = control.verify(moment, Evidence(
        events=sealed_events(record["directory"], read_json(record["directory"] / "provider.exit")),
        message_id=message_id, payload=read_outcome_payload(record["directory"], record["outcome"]), word=word))
    verify_delivery(moment, state, observed, message_id)
    require(bool(record["outcome"].get("usage")), f"{moment.name}: the result has no usage")
    return task_id, owner.session_ref(task_id), {**receipt, "message_id": message_id}


def run(owner) -> int:
    control = CONTROLS[owner.provider]
    before = workspace_snapshot(owner.workspace)
    tasks: dict[str, str] = {}
    sessions: dict[str, str] = {}
    guidance: dict[str, dict[str, object]] = {}
    for moment in control.moments:
        tasks[moment.name], sessions[moment.name], guidance[moment.name] = _run_moment(owner, control, moment)
    require(workspace_snapshot(owner.workspace) == before, "guidance control changed the workspace")
    names = tuple(tasks)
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
        "provider_launches": len(control.moments), "replay_launches": 0,
        "credentials_in_receipt": False,
        **owner.lifecycle_receipt(),
    }
    return 0
