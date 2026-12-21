"""Bind cleanup to target identity and legacy proof records."""

import json
from pathlib import Path
import sys
import unittest
from argparse import Namespace
from unittest.mock import patch

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.release_verification import cleanup as gate_cleanup
from scripts.release_verification import authorization as cleanup_proof
from scripts.release_verification import receipt as gate_receipt
from scripts.release_verification.native import gate as native_gate
import scripts.acceptance.native_evidence.filesystem as native_evidence_filesystem
from scripts.acceptance.evidence import source as release_commands
from scripts.release_verification import storage as receipt_files
from scripts.release_tests.archive.fixture import ArchiveCase, TAG, REVISION


class CleanupAuthorizationTests(ArchiveCase):
    def test_cleanup_authorization_is_bound_to_the_exact_target_identity(self):
        first = self.root / "cleanup-target-first"
        second = self.root / "cleanup-target-second"
        first.mkdir()
        second.mkdir()
        first_identity = native_evidence_filesystem._directory_identity(first)
        second_identity = native_evidence_filesystem._directory_identity(second)
        receipt = gate_receipt.new_receipt("archive-smoke", TAG, REVISION)
        authorization = cleanup_proof._release_cleanup_authorization(
            receipt, "pass", first_identity,
        )
        receipt["proof"] = {
            "state": "committed",
            "authorization_sha256": authorization,
            "final_verdict": "pass",
        }
        receipt["cleanup"].update({
            "status": "prepared",
            "transaction": {
                "journal_path": str(self.root / "cleanup.json"),
                "authorization_sha256": authorization,
                "target_identity": second_identity,
            },
        })

        with self.assertRaisesRegex(
                release_commands.VerificationError, "release_cleanup_authorization_changed"):
            cleanup_proof._release_cleanup_transaction(receipt)
        self.assertTrue(first.is_dir())
        self.assertTrue(second.is_dir())

    def test_prepared_legacy_duplicate_case_proof_replays_without_rewriting_it(self):
        # Synthetic legacy receipt: exercise the actual cleanup store and replay,
        # without claiming provider or current-source acceptance for this fixture.
        receipt = gate_receipt.new_receipt("native-acceptance", TAG, REVISION)
        receipt["claim"] = "native-acceptance-case-results"
        cases = [{"case_id": "legacy-fixture", "receipt_sha256": "a" * 64}]
        receipt["native_acceptance"] = {"case_receipt_hashes": cases}
        receipt["acceptance"] = {"case_results": cases}
        owner = DirectoryOwner()
        token = owner.adopt_created("legacy release assets", self.assets, self.runner_temp)
        gate_receipt.remember_directory(receipt, token)
        receipt_path = self.root / "legacy-native.json"
        original_write = receipt_files.write_receipt

        def interrupt_terminal(path, value):
            if value.get("completion", {}).get("state") == "complete":
                raise release_commands.VerificationError("forced_legacy_write_failure", "write-receipt")
            return original_write(path, value)

        with patch.object(receipt_files, "write_receipt", side_effect=interrupt_terminal):
            with self.assertRaisesRegex(release_commands.VerificationError, "forced_legacy_write_failure"):
                gate_cleanup.finish_gate(receipt_path, receipt, owner, lambda: None,
                                     "remove", {"assets": self.assets})
        self.assertFalse(self.assets.exists())
        self.assertEqual(self.load_receipt(receipt_path)["completion"]["state"], "prepared")
        args = Namespace(receipt=str(receipt_path), tag=TAG, source_revision=REVISION)
        self.assertEqual(native_gate.finalize_native(args), 0)
        terminal = receipt_path.read_bytes()
        restored = self.load_receipt(receipt_path)
        self.assertEqual(restored["native_acceptance"]["case_receipt_hashes"], cases)
        self.assertEqual(restored["acceptance"]["case_results"], cases)
        self.assertEqual(restored["completion"]["state"], "complete")
        tampered = json.loads(terminal)
        tampered["acceptance"]["case_results"][0]["receipt_sha256"] = "b" * 64
        with self.assertRaisesRegex(release_commands.VerificationError,
                                    "release_cleanup_authorization_changed"):
            cleanup_proof._release_cleanup_transaction(tampered)
        self.assertEqual(native_gate.finalize_native(args), 0)
        self.assertEqual(receipt_path.read_bytes(), terminal)


if __name__ == "__main__":
    unittest.main()
