"""The Antigravity oracle accepts only guidance that agy took at the intended moment."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.guidance import antigravity as agy
from scripts.acceptance.native.guidance.control import Evidence, Event, Moment

MESSAGE = "a" * 32


def answered(prompt: str) -> Event:
    return {"jsonrpc": "2.0", "id": prompt, "result": {"stopReason": "end_turn"}}


def update(kind: str, **fields: object) -> Event:
    return {"jsonrpc": "2.0", "method": "session/update", "params": {"update": {"sessionUpdate": kind, **fields}}}


def text(message: str, value: str) -> Event:
    return update("agent_message_chunk", messageId=message, content={"type": "text", "text": value})


TAKEN, LAST = answered("delegate-brief"), answered("delegate-steer-" + MESSAGE)
RUNS = update("tool_call", toolCallId="c1", status="in_progress")
RAN = update("tool_call_update", toolCallId="c1", status="completed")
THOUGHT = update("agent_thought_chunk", messageId="step-2")
WORD = text("step-3", "word")
BUNDLE = (b"[delegate responses v1]\n[delegate response result_index=0 origin=caller bytes=5]\nessay\n"
          b"[delegate response result_index=1 origin=guidance bytes=4]\nword\n")


class AntigravityGuidanceTests(unittest.TestCase):
    def test_the_moment_comes_from_what_agy_had_open(self):
        self.assertEqual(agy.verify_accepted(agy.TOOL, [RUNS, TAKEN, RAN, WORD, LAST], MESSAGE), 2)
        self.assertEqual(agy.verify_accepted(
            agy.FINAL_TEXT, [text("step-1", "es"), TAKEN, text("step-1", "say"), WORD, LAST], MESSAGE), 2)
        cases: tuple[tuple[str, Moment, list[Event]], ...] = (
            ("after the command", agy.TOOL, [RUNS, RAN, TAKEN, WORD, LAST]),
            ("text, not a command", agy.TOOL, [text("step-1", "es"), TAKEN, WORD, LAST]),
            ("a command, not text", agy.FINAL_TEXT, [text("step-1", "es"), RUNS, TAKEN, RAN, WORD, LAST]),
            ("a thought", agy.FINAL_TEXT, [text("step-1", "es"), THOUGHT, TAKEN, WORD, LAST]),
            ("the finished answer", agy.FINAL_TEXT, [text("step-1", "essay"), TAKEN, WORD, LAST]))
        for name, moment, events in cases:
            with self.subTest(name), self.assertRaises(BlockedFailure):
                agy.verify_accepted(moment, events, MESSAGE)

    def test_the_guidance_must_be_answered_last(self):
        for events in ([RUNS, TAKEN, RAN, WORD], [RUNS, LAST, RAN, TAKEN], [RUNS, RAN, LAST]):
            with self.assertRaises(AcceptanceFailure) as raised:
                agy.verify_accepted(agy.TOOL, events, MESSAGE)
            self.assertNotIsInstance(raised.exception, BlockedFailure)

    def test_the_result_keeps_the_whole_answer_and_ends_with_the_word(self):
        essay = [text("step-1", "es"), TAKEN, text("step-1", "say"), WORD, LAST, text("step-9", "late")]
        longer = [text("step-0", "Hm. "), *essay]
        twice = [RUNS, TAKEN, text("step-2", "word"), RAN, text("step-3", "\n\nword"), LAST]
        for moment, events, payload in (
                (agy.TOOL, [RUNS, TAKEN, RAN, WORD, LAST], b"word"), (agy.TOOL, twice, b"word\n\nword"),
                (agy.TOOL, [text("step-1", "essay"), RUNS, TAKEN, RAN, WORD, LAST], BUNDLE),
                (agy.FINAL_TEXT, essay, BUNDLE),
                (agy.FINAL_TEXT, longer, BUNDLE.replace(b"bytes=5]\nessay", b"bytes=9]\nHm. essay"))):
            agy.verify_answers(moment, Evidence(events, MESSAGE, payload, "word"), events.index(TAKEN) + 1)
        for name, events, payload in (
                ("lost text", longer, BUNDLE), ("invented text", essay, BUNDLE.replace(b"bytes=5]\nessay", b"bytes=9]\nHm. essay"))):
            with self.subTest(name), self.assertRaises(AcceptanceFailure):
                agy.verify_answers(agy.FINAL_TEXT, Evidence(events, MESSAGE, payload, "word"), events.index(TAKEN) + 1)
        for name, moment, payload in (
                ("not followed", agy.TOOL, b"UNGUIDED"), ("both", agy.TOOL, b"word UNGUIDED"), ("one answer", agy.FINAL_TEXT, b"word"),
                ("wrong last answer", agy.FINAL_TEXT, BUNDLE.replace(b"word", b"none")),
                ("cut answer", agy.FINAL_TEXT, BUNDLE.replace(b"bytes=5]\nessay", b"bytes=2]\nes")),
                ("wrong origin", agy.FINAL_TEXT, BUNDLE.replace(b"origin=guidance", b"origin=caller"))):
            with self.subTest(name), self.assertRaises(AcceptanceFailure):
                agy.verify_answers(moment, Evidence(essay, MESSAGE, payload, "word"), 2)

    def test_only_the_guidance_names_the_word(self):
        self.assertIn("`secret`", agy.CONTROL.guidance.format(word="secret"))
        for moment in agy.CONTROL.moments:
            self.assertNotIn("{word}", moment.brief)


if __name__ == "__main__":
    unittest.main()
