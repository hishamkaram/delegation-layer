"""The Codex control accepts only guidance Codex returned, with every answer kept."""

from __future__ import annotations

import json
from pathlib import Path
import sys
import tempfile
import unittest

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.guidance import codex

MESSAGE = "a" * 32
ACCEPTED: dict[str, object] = {"id": f"delegate-steer-{MESSAGE}", "result": {"turnId": "turn"}}
DONE: dict[str, object] = {"method": "turn/completed", "params": {}}


def item(state: str, kind: str, identity: str, **fields: object) -> dict[str, object]:
    return {"method": f"item/{state}", "params": {"item": {"type": kind, "id": identity, **fields}}}


def answer(identity: str, text: str, phase: str | None = "final_answer") -> dict[str, object]:
    return item("completed", "agentMessage", identity, phase=phase, text=text)


RETURNED = item("completed", "userMessage", "user", clientId=MESSAGE)
COMMAND_STARTED = item("started", "commandExecution", "command")
COMMAND_ENDED = item("completed", "commandExecution", "command")
TEXT_STARTED = item("started", "agentMessage", "text", phase="final_answer")
TEXT_DELTA: dict[str, object] = {"method": "item/agentMessage/delta", "params": {"itemId": "text", "delta": "x"}}


class CodexGuidanceTests(unittest.TestCase):
    def test_a_moment_is_open_only_while_its_item_runs(self):
        for name, moment, events, expected in (
                ("command running", codex.COMMAND, [COMMAND_STARTED], True),
                ("command ended", codex.COMMAND, [COMMAND_STARTED, COMMAND_ENDED], False),
                ("text without output", codex.FINAL_TEXT, [TEXT_STARTED], False),
                ("text streaming", codex.FINAL_TEXT, [TEXT_STARTED, TEXT_DELTA], True),
                ("text complete", codex.FINAL_TEXT, [TEXT_STARTED, TEXT_DELTA, answer("text", "x")], False),
                ("turn over", codex.COMMAND, [COMMAND_STARTED, DONE], False)):
            with self.subTest(name):
                self.assertIs(codex.is_open(moment, events), expected)

    def test_read_needs_the_message_back_from_codex(self):
        self.assertEqual(codex.verify_read(codex.COMMAND, [COMMAND_STARTED, ACCEPTED, COMMAND_ENDED, RETURNED], MESSAGE),
                         {"accepted_event": 2, "returned_event": 4})
        for name, events in (
                ("accepted only", [COMMAND_STARTED, ACCEPTED, COMMAND_ENDED]),
                ("returned twice", [COMMAND_STARTED, ACCEPTED, RETURNED, RETURNED]),
                ("refused", [COMMAND_STARTED, {"id": ACCEPTED["id"], "error": {"message": "no"}}, RETURNED])):
            with self.subTest(name), self.assertRaises(AcceptanceFailure):
                codex.verify_read(codex.COMMAND, events, MESSAGE)
        with self.assertRaises(BlockedFailure):
            codex.verify_read(codex.COMMAND, [COMMAND_STARTED, COMMAND_ENDED, ACCEPTED, RETURNED], MESSAGE)

    def test_acknowledgement_is_final_and_follows_the_send(self):
        def states(*names: str) -> list[dict[str, object]]:
            return [{"delivery": {"message_id": MESSAGE, "state": name}} for name in names]
        codex.verify_delivery(codex.COMMAND, states("queued", "unknown", "sent", "acknowledged"), MESSAGE)
        codex.verify_delivery(codex.COMMAND, states("queued", "unknown", "acknowledged"), MESSAGE)
        for observed in (states("queued", "sent"), states("acknowledged", "sent"), states("acknowledged"), []):
            with self.subTest(observed=observed), self.assertRaises(AcceptanceFailure):
                codex.verify_delivery(codex.COMMAND, observed, MESSAGE)

    def test_every_completed_answer_must_be_published(self):
        single = codex.expected_answers([RETURNED, answer("one", "first"), DONE], MESSAGE)
        both = codex.expected_answers([answer("one", "first"), RETURNED, answer("two", "second")], MESSAGE)
        self.assertEqual((single, both), (["first"], ["first", "second"]))
        sections = (b"[delegate responses v1]\n[delegate response result_index=0 origin=caller bytes=5]\nfirst\n"
                    b"[delegate response result_index=1 origin=guidance bytes=6]\nsecond\n")
        codex.verify_answers(codex.COMMAND, b"first", single)
        codex.verify_answers(codex.COMMAND, sections, both)
        for payload, answers in ((b"first\n", single), (b"second", both), (sections, ["second", "first"]), (b"", [])):
            with self.subTest(payload=payload), self.assertRaises(AcceptanceFailure):
                codex.verify_answers(codex.COMMAND, payload, answers)

    def test_answers_follow_the_phases_codex_reports(self):
        final = answer("two", "second")
        for name, events, expected in (
                ("unmarked last text", [RETURNED, answer("one", "first", None)], ["first"]),
                ("unmarked text without a later one", [answer("one", "first", None), RETURNED], ["first"]),
                ("partial answer", [answer("one", "first", "partial_answer"), RETURNED, final], ["first", "second"]),
                ("empty unmarked text", [answer("one", "", None), RETURNED, final], ["second"]),
                ("progress", [answer("one", "first", "commentary"), RETURNED, final], ["second"])):
            with self.subTest(name):
                self.assertEqual(codex.expected_answers(events, MESSAGE), expected)
        for text in ("first", " \n", "\u001c"):
            with self.subTest(text=text), self.assertRaises(BlockedFailure):
                codex.expected_answers([answer("one", text, None), RETURNED, final], MESSAGE)

    def test_an_unfinished_live_line_is_not_read(self):
        with tempfile.TemporaryDirectory(prefix="guidance-") as directory:
            path = Path(directory) / "stdout"
            self.assertEqual(codex.live_events(path), [])
            path.write_bytes(json.dumps(DONE).encode() + b'\n{"method":')
            self.assertEqual(codex.live_events(path), [DONE])


if __name__ == "__main__":
    unittest.main()
