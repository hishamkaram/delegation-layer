"""Aggregate retention and interrupted cleanup with real directory identities."""

from __future__ import annotations

import json
import os
from pathlib import Path
import unittest
from unittest.mock import patch
import sys
import time as time

if __package__ in {None, ""}:
    sys.path.insert(0, str(Path(__file__).resolve().parents[5]))


repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

import scripts.acceptance.native_evidence.aggregate as native_evidence_aggregate
import scripts.acceptance.native_evidence.filesystem as native_evidence_filesystem
from scripts.acceptance.testing.record_fixtures import object_at
from scripts.acceptance.directories import journal as cleanup_journal
from scripts.acceptance.native_evidence import contract as evidence_contract
from scripts.acceptance.native_evidence.retention import operations as retention_operations
from scripts.acceptance.native_evidence import validation as evidence_validation
from scripts.acceptance.native_evidence.tests.matrix import MatrixTestCase


class RetentionTests(MatrixTestCase):
    def test_pending_retention_receipt_never_validates_or_replays(self):
        root = self.root / "native-aggregate-pending-retention"
        value, code = self.matrix.build(root=root, status="PASS")
        self.assertEqual(code, 0)
        receipt = root / evidence_contract.AGGREGATE_RECEIPT_NAME
        value["retention"] = {"configured_count": 3, "status": "pending"}
        receipt.write_text(json.dumps(value, sort_keys=True, separators=(",", ":")) + "\n",
                           encoding="utf-8")
        with self.assertRaisesRegex(evidence_contract.EvidenceError, "aggregate_retention_incomplete"):
            evidence_validation.validate_aggregate_receipt(receipt)
        with self.assertRaises(evidence_contract.EvidenceError):
            native_evidence_aggregate.build_aggregate(
                root, root / evidence_contract.CASE_MATRIX_NAME, receipt,
                tag="v1.2.3", source_revision="a" * 40,
            )

    def test_resolved_retention_prunes_only_old_resolved_roots(self):
        parent = self.root / "aggregates"
        parent.mkdir()
        for name, status, timestamp in (
                ("native-aggregate-oldest", "PASS", 1),
                ("native-aggregate-middle", "BLOCKED", 2),
                ("native-aggregate-newest", "PASS", 3),
                ("native-aggregate-unresolved", "FAIL", 4)):
            old = parent / name
            with patch.object(time, "time_ns", return_value=timestamp):
                self.matrix.build(root=old, status="PASS" if status == "PASS" else "BLOCKED"
                           if status == "BLOCKED" else "PASS", failed_index=0
                           if status == "FAIL" else None, retention_count=32)
        current = parent / "native-aggregate-current"
        value, code = self.matrix.build(root=current, status="PASS", retention_count=2)
        self.assertEqual(code, 0)
        self.assertTrue((parent / "native-aggregate-oldest").exists() is False)
        self.assertFalse((parent / "native-aggregate-middle").exists())
        self.assertTrue((parent / "native-aggregate-newest").exists())
        self.assertTrue((parent / "native-aggregate-unresolved").exists())
        self.assertEqual(value["retention"]["before"]["count"], 4)
        self.assertEqual(value["retention"]["before"]["root_count"], 4)
        self.assertEqual(value["retention"]["after"]["count"], 2)

    def test_retention_never_prunes_the_current_root_when_the_clock_moves_back(self):
        parent = self.root / "aggregates-clock-rollback"
        parent.mkdir()
        old = parent / "native-aggregate-old"
        with patch.object(time, "time_ns", return_value=10):
            self.matrix.build(root=old, status="PASS", retention_count=32)
        current = parent / "native-aggregate-current"
        with patch.object(time, "time_ns", return_value=1):
            value, code = self.matrix.build(root=current, status="PASS", retention_count=1)
        self.assertEqual(code, 0)
        self.assertTrue(current.is_dir())
        self.assertFalse(old.exists())
        self.assertEqual(value["retention"]["after"]["root_count"], 1)

    def test_interrupted_retention_resumes_from_its_cleanup_journal(self):
        parent = self.root / "aggregates-retention-replay"
        parent.mkdir()
        old = parent / "native-aggregate-old"
        self.matrix.build(root=old, status="PASS", retention_count=32)
        current = parent / "native-aggregate-current"
        matrix = self.matrix.make_matrix(current, status="PASS")
        original = cleanup_journal._cleanup_empty
        interrupted = False

        def interrupt_retention(value):
            nonlocal interrupted
            if not interrupted and value.get("label") == "resolved native aggregate retention":
                interrupted = True
                raise RuntimeError("simulated retention interruption")
            return original(value)

        with patch.object(cleanup_journal, "_cleanup_empty", side_effect=interrupt_retention), \
                self.assertRaisesRegex(evidence_contract.EvidenceError, "aggregate_retention_incomplete"):
            native_evidence_aggregate.build_aggregate(
                current, matrix, current / evidence_contract.AGGREGATE_RECEIPT_NAME,
                tag="v1.2.3", source_revision="a" * 40, retention_count=1,
            )
        plan = json.loads((current / evidence_contract.RETENTION_PLAN_NAME).read_text(encoding="utf-8"))
        self.assertEqual(plan["state"], "partial")
        value, code = native_evidence_aggregate.build_aggregate(
            current, matrix, current / evidence_contract.AGGREGATE_RECEIPT_NAME,
            tag="v1.2.3", source_revision="a" * 40, retention_count=1,
        )
        self.assertEqual((code, value["status"]), (0, "PASS"))
        self.assertFalse(old.exists())
        self.assertEqual(
            json.loads((current / evidence_contract.RETENTION_PLAN_NAME).read_text(encoding="utf-8"))["state"],
            "complete",
        )

    def test_new_retention_run_reconciles_an_older_pending_plan_first(self):
        parent = self.root / "aggregates-retention-coordinator"
        parent.mkdir()
        old = parent / "native-aggregate-old"
        self.matrix.build(root=old, status="PASS", retention_count=32)
        first = parent / "native-aggregate-first"
        first_matrix = self.matrix.make_matrix(first, status="PASS")
        original_prepare = cleanup_journal.prepare_directory_cleanup
        interrupted = False

        def interrupt_first_plan(journal, label, identity, quarantine_parent, authorization):
            nonlocal interrupted
            if not interrupted and label == "resolved native aggregate retention":
                interrupted = True
                raise RuntimeError("simulated pending retention plan")
            return original_prepare(
                journal, label, identity, quarantine_parent, authorization,
            )

        with patch.object(retention_operations, "prepare_directory_cleanup", side_effect=interrupt_first_plan), \
                self.assertRaisesRegex(evidence_contract.EvidenceError, "aggregate_retention_incomplete"):
            native_evidence_aggregate.build_aggregate(
                first, first_matrix, first / evidence_contract.AGGREGATE_RECEIPT_NAME,
                tag="v1.2.3", source_revision="a" * 40, retention_count=1,
            )
        self.assertTrue(old.is_dir())
        second = parent / "native-aggregate-second"
        value, code = self.matrix.build(root=second, status="PASS", retention_count=2)
        self.assertEqual((code, value["status"]), (0, "PASS"))
        self.assertFalse(old.exists())
        first_receipt = first / evidence_contract.AGGREGATE_RECEIPT_NAME
        first_value, _ = evidence_validation.validate_aggregate_receipt(
            first_receipt, expected_tag="v1.2.3", expected_source_revision="a" * 40,
        )
        self.assertTrue(first_value["terminal_evidence_published"])
        self.assertEqual((first_value["status"], first_value["unresolved_case_count"]),
                         ("PASS", 0))
        self.assertEqual(object_at(first_value, "retention", "after")["root_count"], 1)
        self.assertEqual(value["retention"]["after"]["root_count"], 2)
        first_plan = json.loads((first / evidence_contract.RETENTION_PLAN_NAME).read_text(encoding="utf-8"))
        self.assertEqual(first_plan["state"], "complete")

    def test_reconciliation_never_rewrites_a_terminal_aggregate(self):
        parent = self.root / "aggregates-terminal-immutable"
        parent.mkdir()
        first = parent / "native-aggregate-first"
        self.matrix.build(root=first, status="PASS", retention_count=1)
        receipt = first / evidence_contract.AGGREGATE_RECEIPT_NAME
        terminal_bytes = receipt.read_bytes()
        plan_path = first / evidence_contract.RETENTION_PLAN_NAME
        plan = json.loads(plan_path.read_text(encoding="utf-8"))
        plan["state"] = "partial"
        native_evidence_filesystem._write_atomic(plan_path, plan)

        second = parent / "native-aggregate-second"
        with self.assertRaisesRegex(evidence_contract.EvidenceError,
                                    "aggregate_retention_plan_invalid"):
            self.matrix.build(root=second, status="PASS", retention_count=2)

        self.assertEqual(receipt.read_bytes(), terminal_bytes)
        self.assertEqual(json.loads(receipt.read_text(encoding="utf-8"))["status"], "PASS")

    def test_reconciliation_skips_complete_terminal_receipt_from_older_schema(self):
        parent = self.root / "aggregates-terminal-older-schema"
        parent.mkdir()
        first = parent / "native-aggregate-first"
        self.matrix.build(root=first, status="PASS", retention_count=1)
        receipt = first / evidence_contract.AGGREGATE_RECEIPT_NAME
        value = json.loads(receipt.read_text(encoding="utf-8"))
        del object_at(value, "cases", 0, "binary_identities")["task_ids"]
        native_evidence_filesystem._write_atomic(receipt, value, evidence_contract.MAX_AGGREGATE_BYTES)
        terminal_bytes = receipt.read_bytes()
        with self.assertRaises(evidence_contract.EvidenceError):
            evidence_validation.validate_aggregate_receipt(receipt)

        second = parent / "native-aggregate-second"
        current, code = self.matrix.build(root=second, status="PASS", retention_count=1)

        self.assertEqual((code, current["status"]), (0, "PASS"))
        self.assertTrue(first.is_dir())
        self.assertEqual(receipt.read_bytes(), terminal_bytes)
        self.assertEqual(current["retention"]["after"]["root_count"], 1)

    def test_retention_never_prunes_pathname_only_unowned_root(self):
        parent = self.root / "aggregates-unowned"
        parent.mkdir()
        old = parent / "native-aggregate-unowned"
        old.mkdir()
        (old / evidence_contract.CASE_ROOT_NAME).mkdir()
        (old / evidence_contract.AGGREGATE_RECEIPT_NAME).write_text(json.dumps({
            "kind": evidence_contract.AGGREGATE_KIND, "status": "PASS",
            "aggregate_root": str(old), "unresolved_case_count": 0,
            "matrix_complete": True, "expected_case_count": len(evidence_contract.EXPECTED_CASES), "case_count": len(evidence_contract.EXPECTED_CASES),
            "cases": [{"status": "PASS", "evidence_status": "RESOLVED"}
                      for _ in evidence_contract.EXPECTED_CASES],
            "completed_at_ns": 1, "terminal_evidence_published": True,
        }), encoding="utf-8")
        current = parent / "native-aggregate-current"
        value, code = self.matrix.build(root=current, status="PASS", retention_count=1)
        self.assertEqual(code, 0)
        self.assertTrue(old.exists())
        self.assertEqual(value["retention"]["before"]["root_count"], 1)

    def test_retention_replacement_race_retains_the_unowned_directory(self):
        parent = self.root / "aggregates-retention-race"
        parent.mkdir()
        old = parent / "native-aggregate-old"
        with patch.object(time, "time_ns", return_value=1):
            self.matrix.build(root=old, status="PASS", retention_count=32)
        current = parent / "native-aggregate-current"
        matrix = self.matrix.make_matrix(current, status="PASS")
        original_prepare = cleanup_journal.prepare_directory_cleanup
        moved = self.root / "retention-original"
        swapped = False
        adopted_pins = []
        original_adopt = cleanup_journal.DirectoryOwner.adopt_created

        def observe_adoption(owner, label, directory, parent):
            token = original_adopt(owner, label, directory, parent)
            if label == "cleanup target" and Path(directory) == old:
                adopted_pins.extend((token.parent_fd, token.directory_fd))
            return token

        def swap_before_prepare(journal, label, identity, quarantine_parent, authorization):
            nonlocal swapped
            if label == "resolved native aggregate retention" and Path(identity["path"]) == old:
                old.rename(moved)
                old.mkdir()
                (old / "replacement-marker").write_text("retain", encoding="utf-8")
                swapped = True
            return original_prepare(
                journal, label, identity, quarantine_parent, authorization,
            )

        with patch.object(cleanup_journal.DirectoryOwner, "adopt_created", observe_adoption), \
                patch.object(retention_operations, "prepare_directory_cleanup",
                             side_effect=swap_before_prepare):
            with self.assertRaisesRegex(evidence_contract.EvidenceError, "aggregate_retention_incomplete"):
                native_evidence_aggregate.build_aggregate(
                    current, matrix, current / evidence_contract.AGGREGATE_RECEIPT_NAME,
                    tag="v1.2.3", source_revision="a" * 40, retention_count=1,
                )
        self.assertTrue(swapped)
        value = json.loads((current / evidence_contract.AGGREGATE_RECEIPT_NAME).read_text(encoding="utf-8"))
        self.assertEqual((value["status"], value["retention"]["status"]), ("FAIL", "partial"))
        self.assertTrue((old / "replacement-marker").is_file())
        self.assertTrue(moved.is_dir())
        self.assertEqual(len(adopted_pins), 2)
        for descriptor in adopted_pins:
            with self.assertRaises(OSError):
                os.fstat(descriptor)


if __name__ == "__main__":
    unittest.main()
