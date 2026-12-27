"""The unshown-question control accepts only a note that locates a real failed question call."""

from __future__ import annotations

import json
from pathlib import Path
import sys
import tempfile
from types import SimpleNamespace
import unittest

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native import unshown_question
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.selection import _scenario


def update(**fields: object) -> bytes:
    return json.dumps({"jsonrpc": "2.0", "method": "session/update", "params": {
        "sessionId": "ses_fixture", "update": {"sessionUpdate": "tool_call_update", **fields}}}).encode()


HANDSHAKE = b'{"jsonrpc":"2.0","id":1,"result":{}}'
READ = update(title="read", status="failed")
RUNNING = update(title="question", status="in_progress")
FAILED = update(title="question", status="failed", rawOutput={"error": "any wording"})


def note(event: int, offset: int) -> dict[str, object]:
    return {"code": "question_unshown", "message": "fixture", "event": event, "offset": offset}


class UnshownQuestionTests(unittest.TestCase):
    stdout = b"\n".join([HANDSHAKE, READ, RUNNING, FAILED, b""])
    offset = len(HANDSHAKE) + len(READ) + len(RUNNING) + 3

    def test_a_located_note_passes(self):
        response = {"diagnostics": [{"code": "optional_usage_unavailable"}, note(4, self.offset)]}
        self.assertEqual(unshown_question.verify_note(response, self.stdout),
                         {"event": 4, "offset": self.offset})

    def test_a_subagent_question_counts(self):
        child = update(title="Ask: question", status="failed")
        response = {"diagnostics": [note(2, len(HANDSHAKE) + 1)]}
        self.assertEqual(unshown_question.verify_note(response, b"\n".join([HANDSHAKE, child])),
                         {"event": 2, "offset": len(HANDSHAKE) + 1})

    def test_several_failed_questions_prove_nothing_but_never_hide_a_missing_note(self):
        stdout = self.stdout + FAILED
        for event, offset in ((4, self.offset), (5, len(self.stdout))):
            with self.subTest(event=event), self.assertRaisesRegex(BlockedFailure, "more than once"):
                unshown_question.verify_note({"diagnostics": [note(event, offset)]}, stdout)
        with self.assertRaisesRegex(AcceptanceFailure, "does not report it"):
            unshown_question.verify_note({"diagnostics": []}, stdout)

    def test_a_missing_duplicate_or_misplaced_note_fails(self):
        cases = {"no diagnostics": {}, "other code": {"diagnostics": [{"code": "empty_output"}]},
                 "duplicate": {"diagnostics": [note(4, self.offset)] * 2},
                 "failed read": {"diagnostics": [note(2, len(HANDSHAKE) + 1)]},
                 "wrong offset": {"diagnostics": [note(4, self.offset + 1)]}}
        for name, response in cases.items():
            with self.subTest(name), self.assertRaises(AcceptanceFailure) as raised:
                unshown_question.verify_note(response, self.stdout)
            self.assertNotIsInstance(raised.exception, BlockedFailure)

    def test_a_model_that_never_asked_proves_nothing(self):
        with self.assertRaises(BlockedFailure):
            unshown_question.verify_note({"diagnostics": []}, b"\n".join([HANDSHAKE, READ, RUNNING]))

    def test_a_malformed_stream_fails(self):
        with self.assertRaisesRegex(AcceptanceFailure, "malformed"):
            unshown_question.verify_note({}, b"{not json")

    def test_only_read_only_opencode_supports_the_scenario(self):
        self.assertEqual(_scenario("opencode:run", "read-only", unshown_question.SCENARIO), "unshown-question")
        for provider, mode in (("opencode:run", "workspace-write"), ("antigravity:print", "read-only")):
            with self.subTest(provider=provider, mode=mode), self.assertRaisesRegex(
                    AcceptanceFailure, "requires opencode:run read-only"):
                _scenario(provider, mode, unshown_question.SCENARIO)

    def test_the_brief_asks_first_and_keeps_the_marker_private(self):
        with tempfile.TemporaryDirectory(prefix="unshown-question-") as directory:
            owner = SimpleNamespace(briefs=Path(directory), workspace_marker="marker.txt", marker_text="SECRET")
            text = unshown_question.write_brief(owner).read_text()
        self.assertLess(text.index("`question`"), text.index("marker.txt"))
        self.assertIn("DELEGATION_LIVE_OK: <file contents>", text)
        self.assertNotIn("SECRET", text)


if __name__ == "__main__":
    unittest.main()
