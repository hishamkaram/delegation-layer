"""The Claude control accepts only a task whose messages were read and whose answers are all published."""

from __future__ import annotations

from pathlib import Path
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest import mock

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.guidance import claude

MESSAGE = claude.Message("0123456789abcdef0123456789abcdef", "WORD1")
NATIVE_ID = "01234567-89ab-cdef-0123-456789abcdef"


class ClaudeGuidanceTests(unittest.TestCase):
    def test_a_receipt_needs_both_the_provider_and_delegate(self):
        echoed = [{"type": "user", "isReplay": True, "uuid": NATIVE_ID}]
        named = [{"type": "result", "user_message_uuids": [NATIVE_ID]}]
        acknowledged = {"deliveries": [{"message_id": MESSAGE.message_id, "state": "acknowledged"}]}
        for events in (echoed, named):
            claude.verify_deliveries(acknowledged, [MESSAGE], events)
        sent = {"deliveries": [{"message_id": MESSAGE.message_id, "state": "sent"}]}
        written = [{"type": "user", "uuid": NATIVE_ID}]
        for name, state, events in (("not read", acknowledged, []), ("not a receipt", acknowledged, written),
                                    ("only sent", sent, echoed), ("missing", {"deliveries": []}, echoed)):
            with self.subTest(name), self.assertRaises(AcceptanceFailure):
                claude.verify_deliveries(state, [MESSAGE], events)

    def test_a_second_answer_must_be_refused_in_favor_of_the_first(self):
        refused = {"failure": {"reason_code": "request_already_answered", "winner_message_id": "first"}}
        claude.verify_first_answer_won(refused, "first")
        for name, response in (("accepted", {"delivery": {"state": "queued"}}), ("other winner", {"failure": {
                "reason_code": "request_already_answered", "winner_message_id": "second"}}),
                ("other refusal", {"failure": {"reason_code": "interaction_closed", "winner_message_id": "first"}})):
            with self.subTest(name), self.assertRaises(AcceptanceFailure):
                claude.verify_first_answer_won(response, "first")

    def test_the_watch_must_show_work_messages_and_the_same_result(self):
        records = [
            {"type": "output", "output": {"kind": "tool", "tool": {"name": "Bash", "status": "running"}}},
            {"type": "output", "output": {"kind": "text", "text": {"text": "first"}}},
            {"type": "message", "message": {"id": MESSAGE.message_id}},
            {"type": "end", "end": {"verdict": "committed", "result_bytes": 9}},
        ]
        self.assertEqual(claude.verify_watch(records, b"x" * 9, [MESSAGE])["output_kinds"], ["text", "tool"])
        for name, broken, payload in (("no tool", records[1:], b"x" * 9), ("no message", records[:2] + records[3:], b"x" * 9),
                                      ("no end", records[:3], b"x" * 9), ("other result", records, b"x")):
            with self.subTest(name), self.assertRaises(AcceptanceFailure):
                claude.verify_watch(broken, payload, [MESSAGE])

    def test_the_watch_reads_whole_lines_and_an_early_end_proves_nothing(self):
        with tempfile.TemporaryDirectory(prefix="guidance-") as directory:
            path = Path(directory) / "stdout"
            path.write_bytes(b'{"type":"state"}\n{"type":"outp')
            process = SimpleNamespace(stdout_path=path, poll=mock.Mock(return_value={"exit_code": 0}))
            owner = SimpleNamespace(delegate="delegate", state="/state", base=directory,
                                    processes=SimpleNamespace(start=lambda *_: process))
            watch = claude.Watch(owner, "a" * 32)
            self.assertEqual(watch.records(), [{"type": "state"}])
            watch.until(lambda record: record["type"] == "state", "a state")
            with self.assertRaisesRegex(BlockedFailure, "before a tool"):
                watch.until(claude.is_tool("running"), "a tool")


if __name__ == "__main__":
    unittest.main()
