"""The Pi oracle accepts only guidance that reached Pi at the intended moment."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.guidance import pi

MESSAGE = "a" * 32
ACCEPTED: dict[str, object] = {"type": "response", "id": "delegate-steer-" + MESSAGE, "command": "steer", "success": True}
TOOL_START: dict[str, object] = {"type": "tool_execution_start", "toolCallId": "c1"}
TOOL_END: dict[str, object] = {"type": "tool_execution_end", "toolCallId": "c1"}
DELTA: dict[str, object] = {"type": "message_update", "assistantMessageEvent": {"type": "text_delta", "delta": "x"}}
THINKING: dict[str, object] = {"type": "message_update", "assistantMessageEvent": {"type": "thinking_delta", "delta": "x"}}
MESSAGE_END: dict[str, object] = {"type": "message_end"}


class PiGuidanceTests(unittest.TestCase):
    def test_the_moment_comes_from_what_pi_had_open(self):
        for name, moment, before in (("tool", pi.TOOL, [TOOL_START]), ("text", pi.FINAL_TEXT, [DELTA])):
            with self.subTest(name):
                events = [*before, ACCEPTED, MESSAGE_END, TOOL_END]
                self.assertEqual(pi.verify_accepted(moment, events, MESSAGE), 2)
        for name, moment, before in (
                ("after the tool", pi.TOOL, [TOOL_START, TOOL_END]), ("text, not a tool", pi.TOOL, [DELTA]),
                ("after the text", pi.FINAL_TEXT, [DELTA, MESSAGE_END]), ("thinking", pi.FINAL_TEXT, [THINKING]),
                ("a tool, not text", pi.FINAL_TEXT, [DELTA, TOOL_START])):
            with self.subTest(name), self.assertRaises(BlockedFailure):
                pi.verify_accepted(moment, [*before, ACCEPTED], MESSAGE)

    def test_unanswered_or_refused_guidance_fails(self):
        for events in ([DELTA], [DELTA, {**ACCEPTED, "success": False}], [DELTA, {**ACCEPTED, "id": "delegate-brief"}]):
            with self.assertRaises(AcceptanceFailure):
                pi.verify_accepted(pi.FINAL_TEXT, events, MESSAGE)

    def test_the_final_answer_must_be_the_guided_word(self):
        tool, text = pi.TOOL, pi.FINAL_TEXT
        bundle = (b"[delegate responses v1]\n[delegate response result_index=0 origin=caller bytes=5]\nessay\n"
                  b"[delegate response result_index=1 origin=guidance bytes=4]\nword\n")
        pi.verify_answers(tool, b"word\n", "word")
        pi.verify_answers(text, bundle, "word")
        for name, moment, payload in (
                ("not followed", tool, b"UNGUIDED"), ("one answer", text, b"word"),
                ("two answers", tool, bundle), ("wrong last answer", text, bundle.replace(b"word", b"none")),
                ("wrong origin", text, bundle.replace(b"origin=guidance", b"origin=caller"))):
            with self.subTest(name), self.assertRaises(AcceptanceFailure):
                pi.verify_answers(moment, payload, "word")

    def test_only_the_guidance_names_the_word(self):
        self.assertIn("`secret`", pi.CONTROL.guidance.format(word="secret"))
        for moment in pi.CONTROL.moments:
            self.assertNotIn("{word}", moment.brief)


if __name__ == "__main__":
    unittest.main()
