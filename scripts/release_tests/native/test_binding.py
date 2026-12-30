"""Bind native finalization to one verified archive and its exact case evidence."""

import hashlib
import json
from pathlib import Path
import sys
import unittest
from argparse import Namespace
from unittest.mock import patch

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_verification import installation
from scripts.release_verification.native import gate as native_gate
from scripts.release_verification.transport import repeat
import scripts.acceptance.native_evidence.contract as native_evidence_contract
from scripts.acceptance.evidence import source as release_commands
from scripts.release_tests.archive.fixture import TAG, REVISION
from scripts.release_tests.native.fixture import NativeCase


class NativeBindingTests(NativeCase):
    def test_native_finalizer_binds_archive_receipt_and_cleans_after_success(self):
        self.assertEqual(self.verify(), 0)
        exit_file = self.root / "acceptance.exit"
        exit_file.write_text("0\n", encoding="ascii")
        aggregate_receipt = self.write_aggregate(source_revision=REVISION)
        final_receipt_path = self.root / "native-receipt.json"
        code = native_gate.finalize_native(Namespace(
            receipt=str(final_receipt_path),
            archive_receipt=str(self.receipt_path),
            aggregate_receipt=str(aggregate_receipt),
            assets_dir=str(self.assets),
            extract_dir=str(self.extract),
            acceptance_outcome="success",
            exit_code_file=str(exit_file),
            tag=TAG,
            source_revision=REVISION,
        ))
        self.assertEqual(code, 0)
        receipt = json.loads(final_receipt_path.read_text(encoding="utf-8"))
        self.assertEqual(receipt["verdict"], "pass")
        self.assertEqual(receipt["acceptance"]["exit_code"], 0)
        archive_receipt = self.load_receipt()
        self.assertEqual(receipt["binaries"], archive_receipt["binaries"])
        self.assertEqual(receipt["archive_receipt_sha256"], hashlib.sha256(self.receipt_path.read_bytes()).hexdigest())
        self.assertEqual(receipt["aggregate_receipt_sha256"],
                         hashlib.sha256(aggregate_receipt.read_bytes()).hexdigest())
        self.assertEqual(len(receipt["native_acceptance"]["case_receipt_hashes"]), len(native_evidence_contract.EXPECTED_CASES))
        self.assertTrue(all(len(item["receipt_sha256"]) == 64
                            for item in receipt["native_acceptance"]["case_receipt_hashes"]))
        self.assertEqual(receipt["cleanup"]["status"], "complete")
        self.assertFalse(self.assets.exists())
        transaction = receipt["cleanup"]["transaction"]
        journal_data = Path(transaction["journal_path"]).read_bytes()
        self.assertEqual(hashlib.sha256(journal_data).hexdigest(), transaction["journal_sha256"])
        journal = json.loads(journal_data)
        self.assertEqual(journal["state"], "complete")
        self.assertEqual(journal["authorization_sha256"], transaction["authorization_sha256"])
        self.assertEqual(journal["target"], transaction["target_identity"])

    def test_native_finalizer_accepts_an_interrupted_read_only_after_its_own_success(self):
        gh = self.fake_bin / "gh"
        gh.write_text(gh.read_text().replace("#!/bin/sh\n", (
            "#!/bin/sh\nif [ ! -e \"$0.called\" ]; then\n  : >\"$0.called\"\n"
            "  printf 'unexpected EOF\\n' >&2\n  exit 1\nfi\n"), 1))
        with patch.object(repeat, "sleep"):
            self.assertEqual(self.verify(), 0)
        archived = self.load_receipt()
        self.assertEqual([(row["name"], row["exit_code"]) for row in archived["commands"][:2]],
                         [("github-release-ref", 1), ("github-release-ref-attempt-2", 0)])
        aggregate_receipt = self.write_aggregate()
        exit_file = self.root / "acceptance.exit"
        exit_file.write_text("0\n", encoding="ascii")

        def finalize(name: str) -> dict:
            receipt = self.root / f"{name}.json"
            native_gate.finalize_native(Namespace(
                receipt=str(receipt), archive_receipt=str(self.receipt_path),
                aggregate_receipt=str(aggregate_receipt), assets_dir=str(self.assets),
                extract_dir=str(self.extract), acceptance_outcome="success",
                exit_code_file=str(exit_file), tag=TAG, source_revision=REVISION))
            return json.loads(receipt.read_text(encoding="utf-8"))

        for name, failed in (("unsettled-read", 1), ("packaged-command", 2)):
            changed = json.loads(json.dumps(archived))
            changed["commands"][failed]["exit_code"] = 1
            self.receipt_path.write_text(json.dumps(changed), encoding="utf-8")
            with self.subTest(failed=changed["commands"][failed]["name"]):
                self.assertEqual(finalize(name)["failure"]["code"], "archive_receipt_inconclusive")
        self.receipt_path.write_text(json.dumps(archived), encoding="utf-8")
        self.assertEqual(finalize("settled-read")["verdict"], "pass")

    def test_native_finalizer_binds_every_case_digest_and_rejects_tampering(self):
        self.assertEqual(self.verify(), 0)
        aggregate_receipt = self.write_aggregate()
        aggregate = json.loads(aggregate_receipt.read_text(encoding="utf-8"))
        compact = Path(aggregate["cases"][0]["receipt_path"])
        compact.write_text(compact.read_text(encoding="utf-8") + "tampered\n", encoding="utf-8")
        exit_file = self.root / "acceptance.exit"
        exit_file.write_text("0\n", encoding="ascii")
        final_receipt_path = self.root / "native-tampered-case.json"
        code = native_gate.finalize_native(Namespace(
            receipt=str(final_receipt_path), archive_receipt=str(self.receipt_path),
            aggregate_receipt=str(aggregate_receipt), assets_dir=str(self.assets),
            extract_dir=str(self.extract), acceptance_outcome="success",
            exit_code_file=str(exit_file), tag=TAG, source_revision=REVISION,
        ))
        self.assertEqual(code, 1)
        receipt = json.loads(final_receipt_path.read_text(encoding="utf-8"))
        self.assertEqual(receipt["failure"]["code"], "aggregate_case_digest_mismatch")
        self.assertTrue(self.assets.exists())

    def test_native_finalizer_rejects_tampered_case_cleanup_authorization(self):
        self.assertEqual(self.verify(), 0)
        aggregate_receipt = self.write_aggregate()
        aggregate = json.loads(aggregate_receipt.read_text(encoding="utf-8"))
        first = aggregate["cases"][0]
        compact_path = Path(first["receipt_path"])
        compact = json.loads(compact_path.read_text(encoding="utf-8"))
        compact["source_proof"]["binary_identities"]["paths"]["delegate"] = str(self.root / "foreign" / "delegate")
        compact_bytes = (json.dumps(
            compact, sort_keys=True, separators=(",", ":"), allow_nan=False,
        ) + "\n").encode()
        compact_path.write_bytes(compact_bytes)
        first["receipt_sha256"] = hashlib.sha256(compact_bytes).hexdigest()
        first["binary_identities"] = compact["source_proof"]["binary_identities"]
        aggregate_receipt.write_text(
            json.dumps(aggregate, sort_keys=True, separators=(",", ":")) + "\n",
            encoding="utf-8",
        )
        exit_file = self.root / "acceptance.exit"
        exit_file.write_text("0\n", encoding="ascii")
        final_receipt = self.root / "native-case-binary-mismatch.json"
        code = native_gate.finalize_native(Namespace(
            receipt=str(final_receipt), archive_receipt=str(self.receipt_path),
            aggregate_receipt=str(aggregate_receipt), assets_dir=str(self.assets),
            extract_dir=str(self.extract), acceptance_outcome="success",
            exit_code_file=str(exit_file), tag=TAG, source_revision=REVISION,
        ))
        self.assertEqual(code, 1)
        self.assertEqual(self.load_receipt(final_receipt)["failure"]["code"],
                         "aggregate_case_cleanup_journal_invalid")
        self.assertTrue(self.assets.exists())

    def test_native_finalizer_rejects_case_binaries_not_bound_to_archive(self):
        self.assertEqual(self.verify(), 0)
        selected = {name: str((self.extract / name).resolve()) for name in installation.BINARIES}
        selected["delegate"] = str(self.root / "foreign" / "delegate")
        # Build and authorize this independently valid case before aggregate sealing.
        aggregate_receipt = self.write_aggregate(first_case_paths=selected)
        aggregate = json.loads(aggregate_receipt.read_text(encoding="utf-8"))
        self.assertEqual(aggregate["status"], "PASS")
        self.assertEqual(aggregate["cases"][0]["binary_identities"]["paths"], selected)
        exit_file = self.root / "acceptance.exit"
        exit_file.write_text("0\n", encoding="ascii")
        final_receipt = self.root / "native-case-binary-selection.json"
        code = native_gate.finalize_native(Namespace(
            receipt=str(final_receipt), archive_receipt=str(self.receipt_path),
            aggregate_receipt=str(aggregate_receipt), assets_dir=str(self.assets),
            extract_dir=str(self.extract), acceptance_outcome="success",
            exit_code_file=str(exit_file), tag=TAG, source_revision=REVISION,
        ))
        self.assertEqual(code, 1)
        self.assertEqual(self.load_receipt(final_receipt)["failure"]["code"],
                         "native_case_binary_selection_mismatch")
        self.assertTrue(self.assets.exists())

    def test_native_finalizer_rejects_a_packaged_archive_receipt_replay(self):
        self.assertEqual(self.verify(), 0)
        terminal_bytes = self.receipt_path.read_bytes()
        args = Namespace(
            receipt=str(self.receipt_path), archive_receipt=str(self.receipt_path),
            aggregate_receipt=str(self.root / "missing-aggregate.json"),
            assets_dir=str(self.assets), extract_dir=str(self.extract),
            acceptance_outcome="failure", exit_code_file=None, tag=TAG,
            source_revision=REVISION,
        )

        with self.assertRaisesRegex(release_commands.VerificationError,
                                    "release_terminal_receipt_mismatch"):
            native_gate.finalize_native(args)
        self.assertEqual(self.receipt_path.read_bytes(), terminal_bytes)
        self.assertTrue(self.assets.is_dir())

    def test_native_finalizer_allows_compatible_in_place_runner_update(self):
        self.assertEqual(self.verify(), 0)
        (self.extract / "delegate-run").write_bytes(b"#!/bin/sh\nexit 0\n")
        exit_file = self.root / "acceptance.exit"
        exit_file.write_text("0\n", encoding="ascii")
        aggregate_receipt = self.write_aggregate()
        final_receipt_path = self.root / "native-compatible-update.json"
        code = native_gate.finalize_native(Namespace(
            receipt=str(final_receipt_path), archive_receipt=str(self.receipt_path),
            aggregate_receipt=str(aggregate_receipt),
            assets_dir=str(self.assets), extract_dir=str(self.extract),
            acceptance_outcome="success", exit_code_file=str(exit_file),
            tag=TAG, source_revision=REVISION,
        ))
        self.assertEqual(code, 0)
        receipt = json.loads(final_receipt_path.read_text(encoding="utf-8"))
        self.assertEqual(receipt["verdict"], "pass")
        self.assertFalse(self.extract.exists())

    def test_native_finalizer_rejects_binary_path_replacement(self):
        self.assertEqual(self.verify(), 0)
        outside = self.root / "outside-binary"
        outside.write_bytes(b"independent outside target fixture\n")
        (self.extract / "pueue").unlink()
        (self.extract / "pueue").symlink_to(outside)
        exit_file = self.root / "acceptance.exit"
        exit_file.write_text("0\n", encoding="ascii")
        aggregate_receipt = self.write_aggregate()
        final_receipt_path = self.root / "native-path-mismatch.json"
        code = native_gate.finalize_native(Namespace(
            receipt=str(final_receipt_path), archive_receipt=str(self.receipt_path),
            aggregate_receipt=str(aggregate_receipt),
            assets_dir=str(self.assets), extract_dir=str(self.extract),
            acceptance_outcome="success", exit_code_file=str(exit_file),
            tag=TAG, source_revision=REVISION,
        ))
        self.assertEqual(code, 1)
        receipt = json.loads(final_receipt_path.read_text(encoding="utf-8"))
        self.assertEqual(receipt["failure"]["code"], "release_binary_invalid")
        self.assertTrue(self.extract.exists())

    def test_native_finalizer_rejects_changed_archive_checksum_and_writes_receipt(self):
        self.assertEqual(self.verify(), 0)
        (self.assets / "checksums.txt").write_text("changed\n", encoding="ascii")
        aggregate_receipt = self.write_aggregate()
        final_receipt_path = self.root / "native-checksum-mismatch.json"
        code = native_gate.finalize_native(Namespace(
            receipt=str(final_receipt_path), archive_receipt=str(self.receipt_path),
            aggregate_receipt=str(aggregate_receipt),
            assets_dir=str(self.assets), extract_dir=str(self.extract),
            acceptance_outcome="success", exit_code_file=None, tag=TAG,
            source_revision=REVISION,
        ))
        self.assertEqual(code, 1)
        receipt = json.loads(final_receipt_path.read_text(encoding="utf-8"))
        self.assertEqual(receipt["failure"]["code"], "archive_receipt_invalid")
        self.assertTrue(self.assets.exists())

    def test_native_finalizer_missing_archive_receipt_is_inconclusive(self):
        self.assertEqual(self.verify(), 0)
        final_receipt_path = self.root / "native-missing-archive-receipt.json"
        code = native_gate.finalize_native(Namespace(
            receipt=str(final_receipt_path), archive_receipt=str(self.root / "missing.json"),
            assets_dir=str(self.assets), extract_dir=str(self.extract),
            acceptance_outcome="skipped", exit_code_file=None, tag=TAG,
            source_revision=REVISION,
        ))
        self.assertEqual(code, 1)
        receipt = json.loads(final_receipt_path.read_text(encoding="utf-8"))
        self.assertEqual(receipt["failure"]["code"], "archive_receipt_missing_or_invalid")
        self.assertTrue(self.assets.exists())
        self.assertIn(str(self.assets), receipt["cleanup"]["retained_paths"])

    def test_native_finalizer_rejects_release_identity_tampering(self):
        self.assertEqual(self.verify(), 0)
        aggregate_receipt = self.write_aggregate()
        archive = self.load_receipt()
        archive["release_identity"]["ref"] = "refs/heads/main"
        self.receipt_path.write_text(json.dumps(archive), encoding="utf-8")
        final_receipt_path = self.root / "native-release-identity-tampered.json"
        code = native_gate.finalize_native(Namespace(
            receipt=str(final_receipt_path), archive_receipt=str(self.receipt_path),
            aggregate_receipt=str(aggregate_receipt), assets_dir=str(self.assets),
            extract_dir=str(self.extract), acceptance_outcome="success",
            exit_code_file=None, tag=TAG, source_revision=REVISION,
        ))
        self.assertEqual(code, 1)
        receipt = self.load_receipt(final_receipt_path)
        self.assertEqual(receipt["failure"]["code"], "release_identity_unbound")
        self.assertTrue(self.assets.exists())


if __name__ == "__main__":
    unittest.main()
