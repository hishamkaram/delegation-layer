"""The guidance control accepts only guidance that reached Pi at the intended moment."""

from __future__ import annotations

from pathlib import Path
import sys
from types import SimpleNamespace
import unittest

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native import guidance
from scripts.acceptance.native.dispatch import dispatch_argv
from scripts.acceptance.native.selection import _scenario

MESSAGE = "a" * 32
ACCEPTED = {"type": "response", "id": "delegate-steer-" + MESSAGE, "command": "steer", "success": True}
TOOL_START = {"type": "tool_execution_start", "toolCallId": "c1"}
TOOL_END = {"type": "tool_execution_end", "toolCallId": "c1"}
DELTA = {"type": "message_update", "assistantMessageEvent": {"type": "text_delta", "delta": "x"}}
THINKING = {"type": "message_update", "assistantMessageEvent": {"type": "thinking_delta", "delta": "x"}}
MESSAGE_END = {"type": "message_end"}


class GuidanceTests(unittest.TestCase):
    def test_the_moment_comes_from_what_pi_had_open(self):
        for name, before, want in (
                ("tool", [TOOL_START], "tool"), ("text", [DELTA], "text"),
                ("after the tool", [TOOL_START, TOOL_END], None), ("after the text", [DELTA, MESSAGE_END], None),
                ("thinking", [THINKING], None)):
            with self.subTest(name):
                self.assertEqual(guidance.accepted_during([*before, ACCEPTED, MESSAGE_END, TOOL_END], MESSAGE), want)

    def test_unanswered_or_refused_guidance_fails(self):
        for events in ([DELTA], [DELTA, {**ACCEPTED, "success": False}], [DELTA, {**ACCEPTED, "id": "delegate-brief"}]):
            with self.assertRaises(AcceptanceFailure):
                guidance.accepted_during(events, MESSAGE)

    def test_the_final_answer_must_be_the_guided_word(self):
        tool, text = guidance.CASES
        bundle = (b"[delegate responses v1]\n[delegate response result_index=0 origin=caller bytes=5]\nessay\n"
                  b"[delegate response result_index=1 origin=guidance bytes=4]\nword\n")
        guidance.verify_answers(tool, b"word\n", "word")
        guidance.verify_answers(text, bundle, "word")
        for name, case, payload in (
                ("not followed", tool, b"UNGUIDED"), ("one answer", text, b"word"),
                ("two answers", tool, bundle), ("wrong last answer", text, bundle.replace(b"word", b"none")),
                ("wrong origin", text, bundle.replace(b"origin=guidance", b"origin=caller"))):
            with self.subTest(name), self.assertRaises(AcceptanceFailure):
                guidance.verify_answers(case, payload, "word")

    def test_only_pi_with_a_shell_is_supported_and_interactive(self):
        self.assertEqual(_scenario("pi:json", "workspace-write", guidance.SCENARIO), "guidance")
        for provider, mode in (("pi:json", "read-only"), ("codex:exec", "workspace-write")):
            with self.subTest(provider=provider), self.assertRaisesRegex(AcceptanceFailure, "guidance"):
                _scenario(provider, mode, guidance.SCENARIO)
        owner = SimpleNamespace(provider="pi:json", mode="workspace-write", workspace="/workspace",
                                scenario=guidance.SCENARIO, args=SimpleNamespace(),
                                task_command_prefix=lambda: ["delegate"])
        self.assertIn("--interactive", dispatch_argv(owner, "a" * 32, Path("/brief")))


if __name__ == "__main__":
    unittest.main()
