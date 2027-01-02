"""Live control: guidance reaches a running Claude or CCR task and every answer is in its result.

A live `delegate attach` decides when each message is sent, so the same run also
proves that a watcher sees the task while it works. Whether the model does what a
message asks is recorded, never required: that belongs to the model.
"""

from __future__ import annotations

from collections.abc import Callable, Mapping, Sequence
from dataclasses import dataclass
import json
from pathlib import Path
import secrets
import time
from typing import Any

from scripts.acceptance.evidence.files import read_json, write_json
from scripts.acceptance.evidence.records import parse_json_output
from scripts.acceptance.evidence.validation import AcceptanceFailure, require
from scripts.acceptance.native.constants import (
    CANONICAL_TASK_BUDGET, GUIDANCE_AGENT_SCENARIO, TASK_BUDGET, WATCH_SECONDS)
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.guidance.answers import sections
from scripts.acceptance.native.guidance.steering import send
from scripts.acceptance.native.permissions import sealed_events
from scripts.acceptance.native.question import interactive_request
from scripts.acceptance.native.workspace import workspace_snapshot
from scripts.acceptance.paths.operations import write_bytes
from scripts.acceptance.tasks.publication import read_outcome_payload

STARTED = "DELEGATION_LIVE_STARTED"
AGENT_DONE = "DELEGATION_LIVE_AGENT_DONE"
# The final text takes longer than this to write, so the message lands during it.
FINAL_TEXT_DELAY_SECONDS = 3

Record = Mapping[str, Any]


@dataclass(frozen=True)
class Message:
    message_id: str
    word: str

    @property
    def native_id(self) -> str:
        """Return the message ID in the form the provider prints it."""
        value = self.message_id
        return "-".join((value[:8], value[8:12], value[12:16], value[16:20], value[20:]))


def read_ids(events: Sequence[Record]) -> set[str]:
    """Return the message IDs that the provider itself reports as read."""
    found: set[str] = set()
    for event in events:
        if event.get("type") == "user" and event.get("isReplay") is True and isinstance(event.get("uuid"), str):
            found.add(event["uuid"])
        named = event.get("user_message_uuids") if event.get("type") == "result" else None
        if isinstance(named, list):
            found.update(item for item in named if isinstance(item, str))
    return found


def is_tool(status: str) -> Callable[[Record], bool]:
    def matches(record: Record) -> bool:
        output = record.get("output")
        tool = output.get("tool") if isinstance(output, dict) else None
        if not isinstance(tool, dict) or tool.get("status") != status:
            return False
        # A finished tool has no name; only the shell command prints this text.
        return tool.get("name") == "Bash" if status == "running" else "SLEPT" in json.dumps(tool)
    return matches


def is_text(expected: str) -> Callable[[Record], bool]:
    def matches(record: Record) -> bool:
        output = record.get("output")
        return isinstance(output, dict) and output.get("kind") == "text" and expected in json.dumps(output)
    return matches


class Watch:
    """One live `delegate attach` whose records arrive while the task runs."""

    def __init__(self, owner, task_id: str):
        self._process = owner.processes.start("guidance-attach", [
            owner.delegate, "--root", owner.state, "attach", task_id, "--json", "--all-output"], owner.base)
        self._path = Path(self._process.stdout_path)

    def records(self) -> list[Record]:
        # The last piece can still be half written.
        lines = self._path.read_bytes().split(b"\n")[:-1]
        return [json.loads(line) for line in lines]

    def until(self, wanted: Callable[[Record], bool], label: str) -> None:
        deadline = time.monotonic() + WATCH_SECONDS
        while time.monotonic() < deadline:
            # Observe the exit first, so records written just before it are still read.
            ended = self._process.poll() is not None
            if any(wanted(record) for record in self.records()):
                return
            if ended:
                raise BlockedFailure(f"the task ended before {label}; the case proved nothing")
            time.sleep(0.1)
        raise AcceptanceFailure(f"attach never showed {label}")

    def finish(self) -> list[Record]:
        self._process.wait(timeout=60, expected=0)
        return self.records()


def write_brief(owner, final_word: str) -> Path:
    if owner.scenario == GUIDANCE_AGENT_SCENARIO:
        text = (
            "Use your Agent tool once, with run_in_background true, to start one agent. Its whole task is: run the "
            f"Bash command `sleep 25` in the foreground, then reply {AGENT_DONE}. Do not wait for it. Right after "
            f"you started it, reply with only {STARTED} and end your turn. When you are told that the agent "
            f"finished, reply with only {final_word}. ")
    else:
        text = (
            "Work in this order. First call your AskUserQuestion tool once, with exactly one single-select question "
            "`Choose a color` and exactly two options, `Blue` and `Green`, and wait for the answer. Then run this "
            "Bash command exactly once, in the foreground: `sleep 12; echo SLEPT`. Then use no more tools and "
            "write a story of about 500 words about a lighthouse keeper that names the chosen color. ")
    path = owner.briefs / f"{owner.scenario}.txt"
    write_bytes(path, (text + "Do not read or write any files.\n").encode())
    return path


def _steer(owner, name: str, task_id: str, text: str, word: str) -> Message:
    return Message(send(owner, name, task_id, text + "\n"), word)


def random_word() -> str:
    return "WORD" + secrets.token_hex(4).upper()


def _answer_too_late(owner, task_id: str, request_id: str, winner: str) -> None:
    """Answer a question again and require the refusal to name the first answer."""
    answers = owner.briefs / "late-answer.json"
    write_json(answers, {"1": ["Green"]})
    response = parse_json_output(owner.direct(
        "late-reply", [*owner.task_command_prefix(), "reply", task_id, "--request", request_id,
                       "--answers", answers, "--id", secrets.token_hex(16), "--json"], expected=2, timeout=45), "late-reply")
    verify_first_answer_won(response, winner)


def verify_first_answer_won(response: Mapping[str, object], winner: str) -> None:
    failure = response.get("failure")
    require(response.get("delivery") is None and isinstance(failure, dict) and
            failure.get("reason_code") == "request_already_answered" and
            failure.get("winner_message_id") == winner, "a second answer was not refused in favor of the first")


def _guide_every_phase(owner, task_id: str, watch: Watch) -> list[Message]:
    """Send guidance beside an open question, during a tool and during the final text."""
    pending, _, _ = owner.wait_for_interaction(task_id, pending=True)
    request_id, turn_id = interactive_request(pending)
    words = [random_word() for _ in range(3)]
    messages = [_steer(owner, "steer-question", task_id,
                      f"Also include the exact word {words[0]} in your story.", words[0])]
    winner, _ = owner.reply_interaction(task_id, request_id, turn_id)
    _answer_too_late(owner, task_id, request_id, winner)
    watch.until(is_tool("running"), "a running command")
    messages.append(_steer(owner, "steer-tool", task_id,
                          f"Also include the exact word {words[1]} in your story.", words[1]))
    watch.until(is_tool("completed"), "the finished command")
    time.sleep(FINAL_TEXT_DELAY_SECONDS)
    messages.append(_steer(owner, "steer-final", task_id, f"Now reply with only the word {words[2]}.", words[2]))
    return messages


def _guide_beside_agent(owner, task_id: str, watch: Watch) -> list[Message]:
    watch.until(is_text(STARTED), "the first answer")
    word = random_word()
    return [_steer(owner, "steer-agent", task_id, f"Now reply with only the word {word}.", word)]


def verify_deliveries(state: Mapping[str, object], messages: Sequence[Message], events: Sequence[Record]) -> None:
    """Require Delegate's receipt and the provider's own report to agree on every message."""
    deliveries = state.get("deliveries")
    if not isinstance(deliveries, list):
        raise AcceptanceFailure("the task has no deliveries")
    states = {item.get("message_id"): item.get("state") for item in deliveries if isinstance(item, dict)}
    reported = read_ids(events)
    for message in messages:
        require(message.native_id in reported, "the provider never reported a guidance message as read")
        require(states.get(message.message_id) == "acknowledged",
                "a guidance message that the provider read is not acknowledged")


def verify_watch(records: Sequence[Record], payload: bytes, messages: Sequence[Message]) -> dict[str, object]:
    """Require the live watch to show the output, each message and the verified end."""
    require(bool(records) and records[-1].get("type") == "end", "attach did not report the end")
    require(records[-1]["end"].get("verdict") == "committed" and
            records[-1]["end"].get("result_bytes") == len(payload), "attach reported another result")
    outputs = [record["output"] for record in records if record.get("type") == "output"]
    kinds = {output.get("kind") for output in outputs}
    require({"text", "tool"} <= kinds, "attach did not show both text and tools")
    shown = {record["message"].get("id") for record in records if record.get("type") == "message"}
    require({message.message_id for message in messages} <= shown, "attach did not show every guidance message")
    return {"records": len(records), "output_kinds": sorted(str(kind) for kind in kinds)}


def run(owner) -> int:
    before = workspace_snapshot(owner.workspace)
    beside_agent = owner.scenario == GUIDANCE_AGENT_SCENARIO
    final_word = random_word()
    task_id = owner.dispatch("fresh", write_brief(owner, final_word))
    watch = Watch(owner, task_id)
    messages = (_guide_beside_agent if beside_agent else _guide_every_phase)(owner, task_id, watch)
    owner.wait_done("fresh", task_id)
    state, _, _ = owner.wait_for_interaction(task_id)
    owner.collect("fresh-collect", task_id)
    owner.task_binding(task_id)
    record = owner.records["fresh-collect"]
    payload = read_outcome_payload(record["directory"], record["outcome"])
    verify_deliveries(state, messages, sealed_events(record["directory"], read_json(record["directory"] / "provider.exit")))
    answers = sections(payload)
    origins = [answer.origin for answer in answers]
    expected = ["caller", "guidance", "task-notification"] if beside_agent else ["caller", "guidance"]
    require(origins == expected, f"the result has the answers {origins}, not {expected}")
    observed = verify_watch(watch.finish(), payload, messages)
    require(workspace_snapshot(owner.workspace) == before, "guidance control changed the workspace")
    owner.replay({"fresh": record}, names=("fresh",))
    session = owner.session_ref(task_id)
    owner.shutdown()
    owner.success_receipt = {
        "gate": "acceptance-native", "status": "passed", "provider": owner.provider,
        "mode": owner.mode, "scenario": owner.scenario,
        "task_budget": TASK_BUDGET, "canonical_task_budget": CANONICAL_TASK_BUDGET,
        "requested_model": getattr(owner.args, "model", None),
        "requested_effort": getattr(owner.args, "effort", None),
        **owner.provider_runtime_receipt(),
        "tasks": {"fresh": task_id}, "provider_sessions": {"fresh": session},
        "answer_origins": origins, "attach": observed,
        # Judged on the answer each message belongs to: the last message has its own answer.
        "followed": [message.word.encode() in answers[0 if index < len(messages) - 1 else 1].body
                     for index, message in enumerate(messages)],
        "provider_launches": 1, "replay_launches": 0,
        "credentials_in_receipt": False,
        **owner.lifecycle_receipt(),
    }
    return 0
