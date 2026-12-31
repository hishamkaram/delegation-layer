"""Pi oracle: guidance reaches Pi while a tool runs and while it writes its answer.

No brief contains the word that the guidance asks for, so only delivered
guidance can put the word into the result. Pi's own sealed output shows what Pi
was doing when it accepted the guidance.
"""

from __future__ import annotations

from collections.abc import Sequence
import re

from scripts.acceptance.evidence.validation import AcceptanceFailure, require
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.guidance.control import Control, Event, Evidence, Moment

SECTION = re.compile(rb"^\[delegate response result_index=(\d+) origin=(\w+) bytes=(\d+)\]\n", re.MULTILINE)

TOOL = Moment("during-tool", (
    "Run the shell command `sleep 20` exactly once and wait until it ends. Then reply with exactly "
    "`UNGUIDED`. Do not read or write any files.\n"))
FINAL_TEXT = Moment("during-text", (
    "Without using any tools, write a plain essay of about 700 words about the history of lighthouses. "
    "Write the essay directly as your reply.\n"))
# Guidance during a tool changes the only answer; guidance during the answer adds a second one.
ORIGINS = {TOOL.name: ("caller",), FINAL_TEXT.name: ("caller", "guidance")}


def is_over(events: Sequence[Event]) -> bool:
    return any(event.get("type") == "agent_settled" for event in events)


def is_open(moment: Moment, events: Sequence[Event]) -> bool:
    """Report whether Pi is running a tool, or writing text with no tool running, after these events."""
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
    return bool(tools) if moment == TOOL else writing and not tools


def verify_accepted(moment: Moment, events: Sequence[Event], message_id: str) -> int:
    """Require Pi to have accepted the message inside the moment; return that event's number."""
    for index, event in enumerate(events):
        if event.get("type") == "response" and event.get("id") == f"delegate-steer-{message_id}":
            require(event.get("success") is True, f"{moment.name}: Pi refused the guidance")
            if not is_open(moment, events[:index]):
                raise BlockedFailure(f"the guidance arrived outside {moment.name}; nothing was proved")
            return index + 1
    raise AcceptanceFailure(f"{moment.name}: Pi never answered the guidance")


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


def verify_answers(moment: Moment, payload: bytes, word: str) -> None:
    found = answers(payload)
    origins = tuple(origin for origin, _ in found)
    require(origins == ORIGINS[moment.name], f"{moment.name} result has the wrong answers: {origins}")
    require(found[-1][1].strip() == word.encode(), f"{moment.name} final answer does not follow the guidance")


def verify(moment: Moment, evidence: Evidence) -> dict[str, object]:
    accepted = verify_accepted(moment, evidence.events, evidence.message_id)
    verify_answers(moment, evidence.payload, evidence.word)
    return {"accepted_event": accepted, "answers": len(ORIGINS[moment.name])}


# Pi has a shell tool only when it may write.
CONTROL = Control(
    permission="workspace-write", moments=(TOOL, FINAL_TEXT),
    guidance="Change of plan: ignore the earlier reply format. Reply with exactly `{word}` and nothing else. Use no tools.\n",
    is_open=is_open, is_over=is_over, verify=verify)
