"""The guidance steps shared by every control that guides one task per moment."""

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
from scripts.acceptance.native.guidance import moments
from scripts.acceptance.native.guidance.control import Moment

MESSAGE = "a" * 32
OTHER = "b" * 32
MOMENT = Moment("moment", "brief")
DONE: dict[str, object] = {"method": "turn/completed", "params": {}}


def final(*others: tuple[str, str], state: str = "acknowledged") -> dict[str, object]:
    """Return the interaction state of a closed task with these deliveries."""
    return {"deliveries": [{"message_id": identity, "state": value} for identity, value in ((MESSAGE, state), *others)]}


class GuidanceMomentTests(unittest.TestCase):
    def test_acknowledgement_is_final_and_follows_the_send(self):
        def states(*names: str) -> list[dict[str, object]]:
            return [{"delivery": {"message_id": MESSAGE, "state": name}} for name in names]
        moments.verify_delivery(MOMENT, final(), states("queued", "unknown", "sent", "acknowledged"), MESSAGE)
        moments.verify_delivery(MOMENT, final(), states("queued", "unknown", "acknowledged"), MESSAGE)
        for observed in (states("queued", "sent"), states("acknowledged", "sent"), states("acknowledged"), []):
            with self.subTest(observed=observed), self.assertRaises(AcceptanceFailure):
                moments.verify_delivery(MOMENT, final(), observed, MESSAGE)
        good = states("queued", "unknown", "acknowledged")
        for name, state in (("another message", final((OTHER, "acknowledged"))), ("sent", final(state="sent")), ("none", {})):
            with self.subTest(name), self.assertRaises(AcceptanceFailure):
                moments.verify_delivery(MOMENT, state, good, MESSAGE)

    def test_an_unfinished_live_line_is_not_read(self):
        with tempfile.TemporaryDirectory(prefix="guidance-") as directory:
            path = Path(directory) / "stdout"
            self.assertEqual(moments.live_events(path), [])
            path.write_bytes(json.dumps(DONE).encode() + b'\n{"method":')
            self.assertEqual(moments.live_events(path), [DONE])


if __name__ == "__main__":
    unittest.main()
