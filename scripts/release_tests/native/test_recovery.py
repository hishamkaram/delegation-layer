"""Recover native cleanup after uncertain publication without replaying work."""

from pathlib import Path
import shutil
import sys
import unittest
from argparse import Namespace
from unittest.mock import patch

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_verification.native import gate as native_gate
from scripts.acceptance.evidence import source as release_commands
from scripts.release_verification import storage as receipt_files
from scripts.acceptance.directories import journal as cleanup_module
from scripts.release_tests.archive.fixture import TAG, REVISION
from scripts.release_tests.native.fixture import NativeCase


class NativeReplayTests(NativeCase):
    def test_native_finalizer_replays_after_terminal_write_interruption(self):
        self.assertEqual(self.verify(), 0)
        aggregate_receipt = self.write_aggregate()
        exit_file = self.root / "acceptance.exit"
        exit_file.write_text("0\n", encoding="ascii")
        final_receipt = self.root / "native-cleanup-replay.json"
        args = Namespace(
            receipt=str(final_receipt), archive_receipt=str(self.receipt_path),
            aggregate_receipt=str(aggregate_receipt), assets_dir=str(self.assets),
            extract_dir=str(self.extract), acceptance_outcome="success",
            exit_code_file=str(exit_file), tag=TAG, source_revision=REVISION,
        )
        original_write = receipt_files.write_receipt
        interrupted = False

        def interrupt_final_write(path, receipt):
            nonlocal interrupted
            completion = receipt.get("completion")
            if (not interrupted and isinstance(completion, dict)
                    and completion.get("state") == "complete"):
                interrupted = True
                raise release_commands.VerificationError("forced_terminal_write_failure", "write-receipt")
            return original_write(path, receipt)

        with patch.object(receipt_files, "write_receipt", side_effect=interrupt_final_write):
            with self.assertRaisesRegex(release_commands.VerificationError,
                                        "forced_terminal_write_failure"):
                native_gate.finalize_native(args)
        prepared = self.load_receipt(final_receipt)
        self.assertEqual(prepared["cleanup"]["status"], "prepared")
        self.assertEqual(prepared["completion"]["state"], "prepared")
        self.assertFalse(self.assets.exists())
        self.assertEqual(native_gate.finalize_native(args), 0)
        terminal = self.load_receipt(final_receipt)
        self.assertEqual((terminal["verdict"], terminal["cleanup"]["status"],
                          terminal["completion"]["state"]),
                         ("pass", "complete", "complete"))

    def test_successful_cleanup_recovery_clears_the_active_failure(self):
        self.assertEqual(self.verify(), 0)
        aggregate_receipt = self.write_aggregate()
        exit_file = self.root / "acceptance.exit"
        exit_file.write_text("0\n", encoding="ascii")
        final_receipt = self.root / "native-cleanup-recovery.json"
        args = Namespace(
            receipt=str(final_receipt), archive_receipt=str(self.receipt_path),
            aggregate_receipt=str(aggregate_receipt), assets_dir=str(self.assets),
            extract_dir=str(self.extract), acceptance_outcome="success",
            exit_code_file=str(exit_file), tag=TAG, source_revision=REVISION,
        )

        with patch.object(cleanup_module, "_cleanup_empty",
                          side_effect=OSError("simulated cleanup interruption")):
            self.assertEqual(native_gate.finalize_native(args), 1)
        self.assertEqual(self.load_receipt(final_receipt)["failure"]["code"],
                         "release_cleanup_failed")
        self.assertEqual(native_gate.finalize_native(args), 0)
        recovered = self.load_receipt(final_receipt)
        self.assertIsNone(recovered["failure"])
        self.assertEqual((recovered["verdict"], recovered["completion"]["state"]),
                         ("pass", "complete"))

    def test_cleanup_never_starts_before_prepared_receipt_is_durable(self):
        self.assertEqual(self.verify(), 0)
        aggregate_receipt = self.write_aggregate()
        exit_file = self.root / "acceptance.exit"
        exit_file.write_text("0\n", encoding="ascii")
        final_receipt = self.root / "native-prepare-failure.json"
        args = Namespace(
            receipt=str(final_receipt), archive_receipt=str(self.receipt_path),
            aggregate_receipt=str(aggregate_receipt), assets_dir=str(self.assets),
            extract_dir=str(self.extract), acceptance_outcome="success",
            exit_code_file=str(exit_file), tag=TAG, source_revision=REVISION,
        )
        original_write = receipt_files.write_receipt
        calls = 0

        def interrupt_prepare(path, receipt):
            nonlocal calls
            calls += 1
            if calls == 2:
                raise release_commands.VerificationError("forced_prepare_write_failure", "write-receipt")
            return original_write(path, receipt)

        with patch.object(receipt_files, "write_receipt", side_effect=interrupt_prepare):
            with self.assertRaisesRegex(release_commands.VerificationError, "forced_prepare_write_failure"):
                native_gate.finalize_native(args)
        self.assertTrue(self.assets.is_dir())
        self.assertTrue(self.extract.is_dir())

    def test_missing_cleanup_target_never_becomes_terminal_success(self):
        self.assertEqual(self.verify(), 0)
        aggregate_receipt = self.write_aggregate()
        exit_file = self.root / "acceptance.exit"
        exit_file.write_text("0\n", encoding="ascii")
        final_receipt = self.root / "native-missing-cleanup-target.json"
        args = Namespace(
            receipt=str(final_receipt), archive_receipt=str(self.receipt_path),
            aggregate_receipt=str(aggregate_receipt), assets_dir=str(self.assets),
            extract_dir=str(self.extract), acceptance_outcome="success",
            exit_code_file=str(exit_file), tag=TAG, source_revision=REVISION,
        )
        original_write = receipt_files.write_receipt
        removed = False

        def remove_after_prepare(path, receipt):
            nonlocal removed
            result = original_write(path, receipt)
            completion = receipt.get("completion")
            if (not removed and isinstance(completion, dict)
                    and completion.get("state") == "prepared"):
                removed = True
                shutil.rmtree(self.assets)
            return result

        with patch.object(receipt_files, "write_receipt", side_effect=remove_after_prepare):
            self.assertEqual(native_gate.finalize_native(args), 1)
        prepared = self.load_receipt(final_receipt)
        self.assertEqual(prepared["cleanup"]["status"], "incomplete")
        self.assertEqual(prepared["completion"]["state"], "prepared")
        self.assertNotEqual(prepared["verdict"], "pass")
        with self.assertRaisesRegex(release_commands.VerificationError, "release_cleanup_failed"):
            native_gate.finalize_native(args)
        self.assertEqual(self.load_receipt(final_receipt)["completion"]["state"], "prepared")


if __name__ == "__main__":
    unittest.main()
