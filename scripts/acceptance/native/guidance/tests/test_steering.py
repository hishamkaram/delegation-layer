"""One message is one steer command whose receipt names that message."""

from __future__ import annotations

import json
from pathlib import Path
import sys
import tempfile
from types import SimpleNamespace
import unittest

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native.guidance.steering import send


class SteeringTests(unittest.TestCase):
    def test_the_message_needs_a_receipt_for_its_own_id(self):
        with tempfile.TemporaryDirectory(prefix="guidance-") as directory:
            commands: list[list[object]] = []

            def owner(answer):
                def direct(_name, argv, **_options):
                    commands.append(argv)
                    (Path(directory) / "stdout").write_text(answer(argv[argv.index("--id") + 1]))
                    return SimpleNamespace(directory=Path(directory))
                return SimpleNamespace(briefs=Path(directory), task_command_prefix=lambda: ["delegate"], direct=direct)

            message_id = send(owner(lambda sent: json.dumps({"delivery": {"message_id": sent}})),
                              "steer-tool", "a" * 32, "text\n")
            brief = Path(directory) / "steer-tool.txt"
            self.assertEqual(commands, [["delegate", "steer", "a" * 32, "--brief", brief, "--id", message_id, "--json"]])
            self.assertEqual(brief.read_bytes(), b"text\n")
            for name, response in (("another message", '{"delivery":{"message_id":"other"}}'), ("no receipt", "{}")):
                with self.subTest(name), self.assertRaisesRegex(AcceptanceFailure, "not durably queued"):
                    send(owner(lambda _sent, value=response: value),
                         "steer-" + name.replace(" ", "-"), "a" * 32, "text\n")


if __name__ == "__main__":
    unittest.main()
