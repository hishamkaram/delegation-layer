"""Codex oracle: guidance is proved read, and no answer is lost.

One task is guided while its command runs and one while its final text streams.
The oracle reads Codex's own sealed stream: the message counts as read only
where Codex returned it, and the expected answers are the ones Codex completed.
Whether the model followed the guidance is not tested.
"""

from __future__ import annotations

from collections.abc import Mapping, Sequence

from scripts.acceptance.evidence.validation import require
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.guidance.answers import sections
from scripts.acceptance.native.guidance.control import Control, Event, Evidence, Moment

MARKED_PHASES = ("final_answer", "partial_answer")
COMMAND = Moment("during-command", (
    "Run exactly one shell command: `sleep 12`. Wait for it to finish, then reply with one short sentence. "
    "Do not run any other command and do not read or write any files.\n"))
FINAL_TEXT = Moment("during-final-text", (
    "Without using any tools, write about 400 words on how rivers shape valleys. "
    "Start directly with the text and do not send any progress message.\n"))


def _params(event: Event) -> Mapping[str, object]:
    params = event.get("params")
    return params if isinstance(params, dict) else {}


def _item(event: Event, method: str, kind: str) -> Mapping[str, object] | None:
    """Return the event's item when it is this kind at this point of its life."""
    item = _params(event).get("item")
    return item if event.get("method") == method and isinstance(item, dict) and item.get("type") == kind else None


def is_over(events: Sequence[Event]) -> bool:
    return any(event.get("method") == "turn/completed" for event in events)


def is_open(moment: Moment, events: Sequence[Event]) -> bool:
    """Report whether the turn is inside the moment after these events."""
    if is_over(events):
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


def verify_answers(moment: Moment, payload: bytes, answers: Sequence[str]) -> None:
    """Require every completed answer in the result: one exactly, several in order."""
    require(bool(answers), f"{moment.name}: Codex completed no final answer")
    if len(answers) == 1:
        require(payload == answers[0].encode(), f"{moment.name}: the single answer is not byte-exact")
        return
    published = iter([(answer.origin, answer.body) for answer in sections(payload)])
    for origin, answer in zip(("caller", "guidance"), answers, strict=True):
        # Membership consumes the iterator, so the next answer must come later.
        require((origin, answer.encode()) in published,
                f"{moment.name}: the {origin} answer is missing or out of order")


def verify(moment: Moment, evidence: Evidence) -> dict[str, object]:
    receipt = verify_read(moment, evidence.events, evidence.message_id)
    answers = expected_answers(evidence.events, evidence.message_id)
    verify_answers(moment, evidence.payload, answers)
    return {**receipt, "answers": len(answers)}


CONTROL = Control(
    permission="read-only", moments=(COMMAND, FINAL_TEXT),
    guidance="Also mention the word `lighthouse` once in your reply.\n",
    is_open=is_open, is_over=is_over, verify=verify)
