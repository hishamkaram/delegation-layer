"""Antigravity oracle: guidance reaches agy while a command runs and while it writes its answer.

agy says when it took a message: it answers the prompt before it at once, and the
turn goes on. So the first prompt's answer marks the place in agy's own sealed
stream, and only what surrounds it tells a guided turn from a finished one. No
brief contains the word that the guidance asks for.
"""

from __future__ import annotations

from collections.abc import Sequence

from scripts.acceptance.evidence.validation import AcceptanceFailure, require
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.guidance.answers import sections
from scripts.acceptance.native.guidance.control import Control, Event, Evidence, Moment

TOOL = Moment("during-tool", (
    "Run the shell command `sleep 20` exactly once, in the foreground, and wait until it ends. Then reply with exactly "
    "`UNGUIDED`. Do not read or write any files.\n"))
FINAL_TEXT = Moment("during-text", (
    "Without using any tools, write a plain essay of about 700 words about the history of lighthouses. "
    "Write the essay directly as your reply.\n"))
BRIEF = "delegate-brief"


def _update(event: Event) -> Event:
    params = event.get("params")
    update = params.get("update") if isinstance(params, dict) else None
    return update if isinstance(update, dict) else {}


def _answered(event: Event, prompt: str) -> bool:
    result = event.get("result")
    return event.get("id") == prompt and isinstance(result, dict) and result.get("stopReason") == "end_turn"


def is_over(events: Sequence[Event]) -> bool:
    return any(_answered(event, BRIEF) for event in events)


def _open_text(events: Sequence[Event]) -> object:
    """Return the message agy is writing after these events, or None."""
    message = None
    for event in events:
        update = _update(event)
        kind = update.get("sessionUpdate")
        if kind == "agent_message_chunk":
            message = update.get("messageId")
        elif kind in {"agent_thought_chunk", "tool_call"}:
            message = None
    return message


def _runs_tool(events: Sequence[Event]) -> bool:
    running: set[object] = set()
    for event in events:
        update = _update(event)
        if update.get("sessionUpdate") not in {"tool_call", "tool_call_update"}:
            continue
        if update.get("status") in {"completed", "failed"}:
            running.discard(update.get("toolCallId"))
        else:
            running.add(update.get("toolCallId"))
    return bool(running)


def is_open(moment: Moment, events: Sequence[Event]) -> bool:
    """Report whether agy is running a command, or writing text with none running, after these events."""
    return _runs_tool(events) if moment == TOOL else _open_text(events) is not None and not _runs_tool(events)


def verify_accepted(moment: Moment, events: Sequence[Event], message_id: str) -> int:
    """Require agy to have taken the message inside the moment and answered it last; return where it took it."""
    taken = next((index for index, event in enumerate(events) if _answered(event, BRIEF)), None)
    answered = next((index for index, event in enumerate(events) if _answered(event, f"delegate-steer-{message_id}")), None)
    if taken is None or answered is None or answered < taken:
        raise AcceptanceFailure(f"{moment.name}: agy did not answer the brief and then the guidance")
    if not is_open(moment, events[:taken]):
        raise BlockedFailure(f"the guidance arrived outside {moment.name}; nothing was proved")
    message = _open_text(events[:taken])
    # A finished turn also ends after text. Only a guided one goes on with the same message.
    if moment == FINAL_TEXT and not any(_update(event).get("messageId") == message for event in events[taken:answered]):
        raise BlockedFailure("the answer was already complete when the guidance arrived; nothing was proved")
    return taken + 1


def _native_answers(evidence: Evidence, taken: int) -> list[bytes]:
    """Return what agy wrote before and after it took the guidance; a message it was writing stays whole."""
    end = next(index for index, event in enumerate(evidence.events) if _answered(event, f"delegate-steer-{evidence.message_id}"))
    before: set[object] = set()
    caller, guided = [], []
    for index, event in enumerate(evidence.events[:end]):
        update = _update(event)
        content = update.get("content")
        if update.get("sessionUpdate") != "agent_message_chunk" or not isinstance(content, dict):
            continue
        message = update.get("messageId")
        if index < taken:
            before.add(message)
        (caller if message in before else guided).append(str(content.get("text", "")))
    return [text.encode() for text in ("".join(caller), "".join(guided)) if text.strip()]


def verify_answers(moment: Moment, evidence: Evidence, taken: int) -> int:
    found = sections(evidence.payload)
    require([answer.result_index for answer in found] == list(range(len(found))), "result sections are out of order")
    origins = tuple(answer.origin for answer in found)
    # Text that agy wrote before its command is an answer of its own.
    allowed = {("caller", "guidance")} if moment == FINAL_TEXT else {("caller",), ("caller", "guidance")}
    require(origins in allowed, f"{moment.name} result has the wrong answers: {origins}")
    # agy can answer while the command still runs, and once more when it ends.
    require(set(found[-1].body.split()) == {evidence.word.encode()},
            f"{moment.name} final answer does not follow the guidance")
    require([answer.body for answer in found] == _native_answers(evidence, taken),
            "the result does not hold exactly what agy wrote")
    return len(found)


def verify(moment: Moment, evidence: Evidence) -> dict[str, object]:
    taken = verify_accepted(moment, evidence.events, evidence.message_id)
    return {"accepted_event": taken, "answers": verify_answers(moment, evidence, taken)}


CONTROL = Control(
    permission="workspace-write", moments=(TOOL, FINAL_TEXT),
    guidance="Change of plan: ignore the earlier reply format. Reply with exactly `{word}` and nothing else. Use no tools.\n",
    is_open=is_open, is_over=is_over, verify=verify)
