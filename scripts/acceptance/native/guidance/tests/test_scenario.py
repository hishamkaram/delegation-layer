"""The guidance steps that every provider shares."""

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
from scripts.acceptance.native.dispatch import dispatch_argv
from scripts.acceptance.native.guidance import scenario
from scripts.acceptance.native.guidance.control import Moment
from scripts.acceptance.native.selection import _scenario

MESSAGE = "a" * 32
OTHER = "b" * 32
MOMENT = Moment("moment", "brief")
DONE: dict[str, object] = {"method": "turn/completed", "params": {}}


def final(*others: tuple[str, str], state: str = "acknowledged") -> dict[str, object]:
    """Return the interaction state of a closed task with these deliveries."""
    return {"deliveries": [{"message_id": identity, "state": value} for identity, value in ((MESSAGE, state), *others)]}


class GuidanceScenarioTests(unittest.TestCase):
    def test_acknowledgement_is_final_and_follows_the_send(self):
        def states(*names: str) -> list[dict[str, object]]:
            return [{"delivery": {"message_id": MESSAGE, "state": name}} for name in names]
        scenario.verify_delivery(MOMENT, final(), states("queued", "unknown", "sent", "acknowledged"), MESSAGE)
        scenario.verify_delivery(MOMENT, final(), states("queued", "unknown", "acknowledged"), MESSAGE)
        for observed in (states("queued", "sent"), states("acknowledged", "sent"), states("acknowledged"), []):
            with self.subTest(observed=observed), self.assertRaises(AcceptanceFailure):
                scenario.verify_delivery(MOMENT, final(), observed, MESSAGE)
        good = states("queued", "unknown", "acknowledged")
        for name, state in (("another message", final((OTHER, "acknowledged"))), ("sent", final(state="sent")), ("none", {})):
            with self.subTest(name), self.assertRaises(AcceptanceFailure):
                scenario.verify_delivery(MOMENT, state, good, MESSAGE)

    def test_an_unfinished_live_line_is_not_read(self):
        with tempfile.TemporaryDirectory(prefix="guidance-") as directory:
            path = Path(directory) / "stdout"
            self.assertEqual(scenario.live_events(path), [])
            path.write_bytes(json.dumps(DONE).encode() + b'\n{"method":')
            self.assertEqual(scenario.live_events(path), [DONE])

    def test_each_provider_runs_interactively_in_its_one_permission(self):
        for provider, mode in (("codex:exec", "read-only"), ("pi:json", "workspace-write")):
            with self.subTest(provider=provider):
                self.assertEqual(_scenario(provider, mode, scenario.SCENARIO), "guidance")
                owner = SimpleNamespace(provider=provider, mode=mode, workspace="/workspace",
                                        scenario=scenario.SCENARIO, args=SimpleNamespace(),
                                        task_command_prefix=lambda: ["delegate"])
                self.assertIn("--interactive", dispatch_argv(owner, "a" * 32, Path("/brief")))
        for provider, mode in (("claude:print", "read-only"), ("codex:exec", "workspace-write"),
                               ("codex:review", "read-only"), ("pi:json", "read-only")):
            with self.subTest(provider=provider, mode=mode), self.assertRaisesRegex(AcceptanceFailure, "guidance"):
                _scenario(provider, mode, scenario.SCENARIO)


if __name__ == "__main__":
    unittest.main()
