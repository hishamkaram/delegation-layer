"""Native pass, blocked, failure and receipt budget behavior."""

import json
from pathlib import Path
import sys
import unittest
from argparse import Namespace

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_verification import receipt as gate_receipt
from scripts.release_verification import source as gate_source
from scripts.release_verification.native import gate as native_gate
import scripts.acceptance.native_evidence.contract as native_evidence_contract
from scripts.acceptance.evidence import source as release_commands
from scripts.release_verification import storage as receipt_files
from scripts.release_verification.receipt import MAX_RELEASE_RECEIPT_BYTES
from scripts.release_tests.archive.fixture import TAG, REVISION
from scripts.release_tests.native.fixture import NativeCase


class NativeOutcomeTests(NativeCase):
    def test_native_finalizer_keeps_blocked_claims_case_scoped(self):
        self.assertEqual(self.verify(), 0)
        aggregate_receipt = self.write_aggregate(status="BLOCKED", require_pass=True)
        exit_file = self.root / "acceptance.exit"
        exit_file.write_text("2\n", encoding="ascii")
        final_receipt_path = self.root / "native-blocked.json"
        code = native_gate.finalize_native(Namespace(
            receipt=str(final_receipt_path), archive_receipt=str(self.receipt_path),
            aggregate_receipt=str(aggregate_receipt), assets_dir=str(self.assets),
            extract_dir=str(self.extract), acceptance_outcome="failure",
            exit_code_file=str(exit_file), tag=TAG, source_revision=REVISION,
        ))
        self.assertEqual(code, 1)
        receipt = json.loads(final_receipt_path.read_text(encoding="utf-8"))
        self.assertEqual(receipt["failure"]["code"], "native_acceptance_pass_required")
        self.assertEqual(receipt["native_acceptance"]["aggregate_status"], "BLOCKED")
        self.assertEqual(receipt["native_acceptance"]["claims_scope"],
                         "provider-permission-scenario-case-results-only")
        self.assertEqual(len(receipt["native_acceptance"]["case_receipt_hashes"]), len(native_evidence_contract.EXPECTED_CASES))
        self.assertTrue(all(item["status"] == "BLOCKED"
                            for item in receipt["native_acceptance"]["case_receipt_hashes"]))
        self.assertTrue(self.assets.exists())

    def test_native_finalizer_all_blocked_is_neutral_without_pass_policy(self):
        self.assertEqual(self.verify(), 0)
        aggregate_receipt = self.write_aggregate(status="BLOCKED", require_pass=False)
        exit_file = self.root / "acceptance.exit"
        exit_file.write_text("0\n", encoding="ascii")
        final_receipt_path = self.root / "native-blocked-neutral.json"
        code = native_gate.finalize_native(Namespace(
            receipt=str(final_receipt_path), archive_receipt=str(self.receipt_path),
            aggregate_receipt=str(aggregate_receipt), assets_dir=str(self.assets),
            extract_dir=str(self.extract), acceptance_outcome="success",
            exit_code_file=str(exit_file), tag=TAG, source_revision=REVISION,
        ))
        self.assertEqual(code, 0)
        receipt = json.loads(final_receipt_path.read_text(encoding="utf-8"))
        self.assertEqual(receipt["verdict"], "blocked")
        self.assertEqual(receipt["native_acceptance"]["aggregate_status"], "BLOCKED")
        self.assertFalse(self.assets.exists())

    def test_native_failure_retains_binary_and_emits_receipt(self):
        self.assertEqual(self.verify(), 0)
        exit_file = self.root / "acceptance.exit"
        exit_file.write_text("1\n", encoding="ascii")
        aggregate_receipt = self.write_aggregate(status="FAIL")
        final_receipt_path = self.root / "native-failed.json"
        code = native_gate.finalize_native(Namespace(
            receipt=str(final_receipt_path),
            archive_receipt=str(self.receipt_path),
            aggregate_receipt=str(aggregate_receipt),
            assets_dir=str(self.assets),
            extract_dir=str(self.extract),
            acceptance_outcome="failure",
            exit_code_file=str(exit_file),
            tag=TAG,
            source_revision=REVISION,
        ))
        self.assertEqual(code, 1)
        receipt = json.loads(final_receipt_path.read_text(encoding="utf-8"))
        self.assertEqual(receipt["failure"]["code"], "native_acceptance_failed")
        self.assertTrue(self.extract.exists())
        self.assertIn(str(self.assets), receipt["cleanup"]["retained_paths"])
        failed_case = native_evidence_contract.EXPECTED_CASES[0]
        root = aggregate_receipt.parent
        raw_output = (root / failed_case.case_output / "raw-provider-output").read_text(encoding="utf-8")
        self.assertTrue(raw_output)
        self.assertFalse(self.environment["GH_TOKEN"] in raw_output, "fixture reused the fake archive token")
        compact = root / native_evidence_contract.COMPACT_RECEIPT_ROOT_NAME / f"{failed_case.case_id}.json"
        for path in (compact, aggregate_receipt, final_receipt_path):
            self.assertFalse(raw_output in path.read_text(encoding="utf-8"), f"raw output in {path.name}")

    def test_native_failure_distinguishes_unresolved_aggregate_evidence_from_failed_cases(self):
        self.assertEqual(self.verify(), 0)
        path = self.write_aggregate()
        aggregate = json.loads(path.read_text(encoding="utf-8"))
        self.assertEqual(aggregate["case_results_verdict"], "PASS")
        # A failing aggregate may name unresolved evidence beyond the individual cases.
        aggregate.update(status="FAIL", exit_code=1, unresolved_case_count=1,
                         unresolved_cases=["aggregate-retention"])
        path.write_text(json.dumps(aggregate), encoding="utf-8")
        exit_file = self.root / "acceptance.exit"
        exit_file.write_text("1\n", encoding="ascii")
        receipt_path = self.root / "native-unresolved.json"
        code = native_gate.finalize_native(Namespace(
            receipt=str(receipt_path), archive_receipt=str(self.receipt_path),
            aggregate_receipt=str(path), assets_dir=str(self.assets),
            extract_dir=str(self.extract), acceptance_outcome="failure",
            exit_code_file=str(exit_file), tag=TAG, source_revision=REVISION,
        ))
        self.assertEqual(code, 1)
        receipt = json.loads(receipt_path.read_text(encoding="utf-8"))
        self.assertEqual(receipt["failure"], {
            "code": "native_acceptance_evidence_unresolved", "stage": "native-acceptance",
        })
        self.assertTrue(self.extract.exists())
        self.assertIn(str(self.assets), receipt["cleanup"]["retained_paths"])

    def test_native_receipt_keeps_complete_proof_once_within_existing_bound(self):
        self.assertEqual(self.verify(), 0)
        aggregate = self.write_aggregate()
        exit_file = self.root / "acceptance.exit"
        exit_file.write_text("0\n", encoding="ascii")
        receipt_path = self.root / "native-bounded.json"
        self.assertEqual(native_gate.finalize_native(Namespace(
            receipt=str(receipt_path), archive_receipt=str(self.receipt_path),
            aggregate_receipt=str(aggregate), assets_dir=str(self.assets),
            extract_dir=str(self.extract), acceptance_outcome="success",
            exit_code_file=str(exit_file), tag=TAG, source_revision=REVISION,
        )), 0)
        receipt = self.load_receipt(receipt_path)
        self.assertEqual(receipt["source_harness"], gate_source.source_fingerprint("native-acceptance"))
        cases = receipt["native_acceptance"]["case_receipt_hashes"]
        self.assertEqual({case["case_id"] for case in cases},
                         {case.case_id for case in native_evidence_contract.EXPECTED_CASES})
        self.assertNotIn("case_results", receipt["acceptance"])
        self.assertEqual(gate_receipt.MAX_RECEIPT, 32 * 1024)
        self.assertLessEqual(receipt_path.stat().st_size, MAX_RELEASE_RECEIPT_BYTES)
        for bound in (MAX_RELEASE_RECEIPT_BYTES, gate_receipt.MAX_RECEIPT):
            path = self.root / f"oversized-{bound}.json"
            with self.assertRaisesRegex(release_commands.VerificationError, "receipt_too_large"):
                receipt_files.write_receipt(path, {"padding": "x" * bound}, max_bytes=bound)
            self.assertFalse(path.exists())


if __name__ == "__main__":
    unittest.main()
