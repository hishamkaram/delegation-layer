"""Validate scheduler history and execution evidence."""

import hashlib
import json
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.private_cli.scheduler import sequence as sequence
from scripts.acceptance.private_cli.scheduler.occurrences import MINUTE_NS
from scripts.acceptance.private_cli.scheduler.occurrences import Occurrence
from scripts.acceptance.private_cli.scheduler.tests.driver import DriverFixture
from scripts.acceptance.private_cli.scheduler.tests.driver import FIRST_ID
from scripts.acceptance.private_cli.scheduler.tests.driver import SCHEDULE_ID
from scripts.acceptance.private_cli.scheduler.tests.driver import SECOND_ID


class HistoryEvidenceTests(DriverFixture):
    def test_public_history_rejects_unknown_or_malformed_row_kind(self):
        for entry in ({"kind": "future"}, {"kind": "occurrence", "occurrence": []},
                      {"kind": "skip", "skip": {"from": "2026-01-01T00:02:00Z", "to": "2026-01-01T00:01:00Z"}}):
            with self.subTest(entry=entry), self.assertRaises(RuntimeError):
                sequence.history_occurrences({"schedule_history": {"entries": [entry]}})

    def test_overlap_history_requires_actual_skip_with_canonical_open_closed_interval(self):
        case = self.case(self.service())
        case.first_due_ns = MINUTE_NS
        occurrence = {"kind": "occurrence", "occurrence": {"due": "1970-01-01T00:01:00Z"}}
        skipped = {"from": "1970-01-01T00:01:00Z", "to": "1970-01-01T00:02:00Z", "reason": "overlap_active"}
        history = {"schedule_id": SCHEDULE_ID, "entries": [occurrence, {"kind": "skip", "skip": skipped}]}
        with patch.object(case, "command", return_value={"schedule_history": history}):
            sequence.require_overlap_history(case)
        for change in ({"reason": "missed_unavailable"}, {"from": "1970-01-01T00:02:00Z", "to": "1970-01-01T00:03:00Z"},
                       {"to": "1970-01-01T00:01:59Z"}):
            changed = {**history, "entries": [occurrence, {"kind": "skip", "skip": {**skipped, **change}}]}
            with self.subTest(change=change), patch.object(case, "command", return_value={"schedule_history": changed}):
                with self.assertRaisesRegex(RuntimeError, "omitted"):
                    sequence.require_overlap_history(case)

    def test_execution_evidence_refuses_another_occurrence_and_incomplete_inspection(self):
        row = Occurrence(FIRST_ID, SCHEDULE_ID, MINUTE_NS)
        occurrence = {"task_id": FIRST_ID, "schedule_id": SCHEDULE_ID}
        base = {"occurrence": occurrence, "complete": True, "local_evidence": {"provenance": "validated_local"}}
        for changed in ({**base, "occurrence": {**occurrence, "task_id": SECOND_ID}},
                        {**base, "complete": False}, {**base, "local_evidence": {"provenance": "cached"}}):
            with self.subTest(changed=changed), self.assertRaises(RuntimeError):
                sequence.execution_evidence({"schedule_execution": changed}, row)

    def test_public_sealed_logs_must_match_both_manifest_and_real_bytes(self):
        directory = self.base / "sealed-task"
        (directory / "raw").mkdir(parents=True)
        manifest, descriptors = [], []
        for name, content in (("stdout", b"answer"), ("stderr", b"diagnostic")):
            path = directory / "raw" / name
            path.write_bytes(content)
            digest = hashlib.sha256(content).hexdigest()
            manifest.append({"path": "raw/" + name, "size": len(content), "sha256": digest})
            descriptors.append({"path": str(path), "available": True, "sealed": True,
                                "size": len(content), "sha256": digest})
        (directory / "provider.exit").write_text(json.dumps({"raw_manifest": manifest}))
        sequence.require_public_logs({"raw": descriptors}, directory)
        for fault in ({"sha256": "0" * 64}, {"sealed": False}, {"available": False},
                      {"path": str(directory / "other")}, {"size": 100}):
            changed = [{**descriptors[0], **fault}, descriptors[1]]
            with self.subTest(fault=fault), self.assertRaises(RuntimeError):
                sequence.require_public_logs({"raw": changed}, directory)


if __name__ == "__main__":
    unittest.main()
