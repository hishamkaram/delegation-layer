"""Cumulative and turn-specific artifact inventory checks."""

from __future__ import annotations
import hashlib
import json
from pathlib import Path
import tempfile
import unittest
from scripts.acceptance.testing.record_fixtures import array_at
from scripts.acceptance.testing.record_fixtures import object_at
import scripts.acceptance.workspaces.scenarios.lineage as lineage
from scripts.acceptance.workspaces.tests.ancestry import CHILD_ID
from scripts.acceptance.workspaces.tests.ancestry import FIRST_OPERATION
from scripts.acceptance.workspaces.tests.ancestry import ROOT_ID
from scripts.acceptance.workspaces.tests.ancestry import _write_capture


class CaptureInventoryTests(unittest.TestCase):
    """The capture inventory is the exact Go contract: cumulative pair plus the observed-turn pair."""

    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.state = Path(self.directory.name)
        (self.state / "root.json").write_text(json.dumps({"root_id": ROOT_ID}))
        self.capture = _write_capture(self.state, FIRST_OPERATION, CHILD_ID, "6" * 40)
        self.patch, self.names = [object_at(item) for item in array_at(self.capture, "artifacts")]
        self.root = self.state / "workspace-operations" / FIRST_OPERATION / "artifacts"

    def _turn_pair(self):
        pair = []
        for name in ("turn-diff.patch", "turn-name-status.z"):
            data = name.encode() + b"\n"
            (self.root / name).write_bytes(data)
            pair.append({"name": name, "length": len(data), "sha256": hashlib.sha256(data).hexdigest()})
        return pair

    def _verify(self, artifacts, turn=None):
        capture = {**self.capture, "artifacts": artifacts}
        if turn is not None:
            capture["candidate"] = {**object_at(capture, "candidate"), "turn": turn}
        return lineage.verify_capture_receipt(self.state, capture)

    def test_cumulative_pair_is_required_with_or_without_a_turn(self):
        observed = {"status": "observed"}
        for artifacts, turn in (([self.patch], None), ([self.names], None), ([], None),
                                ([self.patch, *self._turn_pair()], observed),
                                (self._turn_pair(), observed)):
            with self.subTest([item["name"] for item in artifacts]):
                with self.assertRaisesRegex(RuntimeError, "cumulative artifact|nonempty patch"):
                    self._verify(artifacts, turn)
        for artifacts in ([self.patch], [self.names]):
            with self.assertRaisesRegex(RuntimeError, "omitted a cumulative artifact"):
                self._verify(artifacts)
        names = {item["name"] for item in self._verify([self.patch, self.names])["artifacts"]}
        self.assertEqual(names, {"diff.patch", "name-status.z"})

    def test_observed_turn_requires_the_complete_turn_pair_and_others_forbid_it(self):
        pair = self._turn_pair()
        base = [self.patch, self.names]
        self.assertEqual(len(self._verify([*base, *pair], {"status": "observed"})["artifacts"]), 4)
        for turn in ({"status": "unavailable"}, None):
            self._verify(base, turn)
            with self.assertRaisesRegex(RuntimeError, "turn artifacts"):
                self._verify([*base, *pair], turn)
        for partial in (pair[:1], pair[1:]):
            with self.assertRaisesRegex(RuntimeError, "turn artifacts"):
                self._verify([*base, *partial], {"status": "observed"})
        with self.assertRaisesRegex(RuntimeError, "turn artifacts"):
            self._verify(base, {"status": "observed"})

    def test_unknown_or_duplicated_artifact_names_are_rejected(self):
        (self.root / "extra.txt").write_bytes(b"x")
        extra = {"name": "extra.txt", "length": 1, "sha256": hashlib.sha256(b"x").hexdigest()}
        with self.assertRaisesRegex(RuntimeError, "allowlisted"):
            self._verify([self.patch, self.names, extra])
        with self.assertRaisesRegex(RuntimeError, "duplicated"):
            self._verify([self.patch, self.names, self.names])

    def test_limit_omission_counts_as_present_and_matches_the_go_descriptor(self):
        omitted = {"name": "name-status.z", "omitted": "limit", "length": 0}
        for variant in (omitted, {**omitted, "sha256": ""}, {**omitted, "truncated": False}):
            evidence = self._verify([self.patch, variant])
            self.assertIn({"name": "name-status.z", "omitted": "limit"}, evidence["artifacts"])
        turn_omitted = {**omitted, "name": "turn-diff.patch"}
        pair = self._turn_pair()
        self._verify([self.patch, self.names, turn_omitted, pair[1]], {"status": "observed"})

    def test_omission_must_be_an_empty_limit_descriptor(self):
        omitted = {"name": "name-status.z", "omitted": "limit", "length": 0}
        invalid = {
            "other reason": ({**omitted, "omitted": "oversize"}, "empty limit descriptor"),
            "nonzero length": ({**omitted, "length": 1}, "empty limit descriptor"),
            "digest present": ({**omitted, "sha256": "a" * 64}, "empty limit descriptor"),
            "digest not a string": ({**omitted, "sha256": 5}, "empty limit descriptor"),
            "truncated": ({**omitted, "truncated": True}, "truncated"),
            "truthy truncated": ({**omitted, "truncated": 1}, "truncated"),
            "reason not a string": ({**omitted, "omitted": 5}, "omitted reason"),
            "length missing": ({"name": "name-status.z", "omitted": "limit"}, "length is invalid"),
            "length boolean": ({**omitted, "length": False}, "length is invalid"),
        }
        for label, (descriptor, message) in invalid.items():
            with self.subTest(label), self.assertRaisesRegex(RuntimeError, message):
                self._verify([self.patch, descriptor])

    def test_complete_artifacts_are_never_truncated(self):
        for flag in (True, 1, "false"):
            with self.subTest(flag), self.assertRaisesRegex(RuntimeError, "truncated"):
                self._verify([self.patch, {**self.names, "truncated": flag}])
        self._verify([self.patch, {**self.names, "truncated": False}])


if __name__ == "__main__":
    unittest.main()
