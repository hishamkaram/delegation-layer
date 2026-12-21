"""Recover prepared release cleanup or revalidate an exact completed receipt."""

from __future__ import annotations

from pathlib import Path
import json

from scripts.release_verification import storage
from scripts.acceptance.directories.journal import cleanup_journal_digest
from scripts.acceptance.directories.journal import prepare_directory_cleanup
from scripts.acceptance.directories.journal import read_directory_cleanup
from scripts.acceptance.directories.journal import resume_directory_cleanup
from scripts.release_verification.receipt import MAX_RELEASE_RECEIPT_BYTES
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.authorization import _release_cleanup_transaction
from scripts.acceptance.evidence.source import _bounded_file_bytes


def _validate_completed_cleanup(receipt: dict) -> int:
    cleanup, transaction, authorization = _release_cleanup_transaction(receipt)
    journal = Path(transaction["journal_path"])
    try:
        record = read_directory_cleanup(journal, authorization)
        digest = cleanup_journal_digest(journal)
    except (OSError, RuntimeError, ValueError) as error:
        raise VerificationError("release_cleanup_journal_invalid", "receipt-replay") from error
    if (receipt.get("verdict") not in {"pass", "blocked"}
            or cleanup.get("status") != "complete"
            or record.get("state") != "complete"
            or record.get("target") != transaction["target_identity"]
            or transaction.get("journal_sha256") != digest):
        raise VerificationError("release_terminal_receipt_invalid", "receipt-replay")
    return 0


def _resume_cleanup_receipt(path: Path, receipt: dict) -> int:
    cleanup, transaction, authorization = _release_cleanup_transaction(receipt)
    journal = Path(transaction["journal_path"])
    expected_journal = path.with_name(path.stem + ".cleanup.json")
    if journal.absolute() != expected_journal.absolute():
        raise VerificationError("release_cleanup_journal_mismatch", "cleanup-replay")
    identity = transaction["target_identity"]
    try:
        if not journal.exists() and not journal.is_symlink():
            prepare_directory_cleanup(
                journal,
                "release verification assets",
                identity,
                Path(identity["parent"]),
                authorization,
            )
        else:
            record = read_directory_cleanup(journal, authorization)
            if record.get("target") != identity:
                raise RuntimeError("release cleanup target identity changed")
        record = resume_directory_cleanup(journal, authorization, identity)
        digest = cleanup_journal_digest(journal)
    except (OSError, RuntimeError, ValueError) as error:
        raise VerificationError("release_cleanup_failed", "cleanup-replay") from error
    if record.get("state") != "complete" or record.get("target") != identity:
        raise VerificationError("release_cleanup_incomplete", "cleanup-replay")
    receipt["verdict"] = receipt["proof"]["final_verdict"]
    receipt["stage"] = "complete"
    identities = cleanup.get("directory_identities")
    removed = list(cleanup.get("removed_paths", []))
    removed.extend(sorted(identities) if isinstance(identities, dict) else [identity["path"]])
    receipt["cleanup"].update({
        "status": "complete",
        "removed_paths": list(dict.fromkeys(removed)),
        "retained_paths": [],
    })
    receipt["cleanup"]["transaction"] = {
        **transaction,
        "journal_sha256": digest,
    }
    receipt["failure"] = None
    receipt["completion"] = {"state": "complete"}
    storage.write_receipt(path, receipt)
    return 0


def _replay_prepared_cleanup(
        path: Path,
        *,
        gate: str,
        claim: str,
        tag: str,
        revision: str) -> int | None:
    if not path.exists() and not path.is_symlink():
        return None
    if path.is_symlink():
        raise VerificationError("release_existing_receipt_invalid", "receipt-replay")
    try:
        raw = _bounded_file_bytes(path, MAX_RELEASE_RECEIPT_BYTES, "release_cleanup_journal_invalid")
        receipt = json.loads(raw)
    except (VerificationError, UnicodeError, json.JSONDecodeError, RecursionError) as error:
        raise VerificationError("release_existing_receipt_invalid", "receipt-replay") from error
    if not isinstance(receipt, dict):
        raise VerificationError("release_existing_receipt_invalid", "receipt-replay")
    matches_request = (receipt.get("gate") == gate and receipt.get("claim") == claim
                       and receipt.get("tag") == tag
                       and receipt.get("source_revision") == revision)
    completion = receipt.get("completion")
    if (isinstance(completion, dict) and completion.get("state") == "complete"):
        if not matches_request:
            raise VerificationError("release_terminal_receipt_mismatch", "receipt-replay")
        return _validate_completed_cleanup(receipt)
    cleanup = receipt.get("cleanup")
    if (receipt.get("verdict") == "fail" and isinstance(cleanup, dict)
            and cleanup.get("status") == "retained-for-investigation"):
        if not matches_request:
            raise VerificationError("release_terminal_receipt_mismatch", "receipt-replay")
        return 1
    if (receipt.get("stage") == "complete" and receipt.get("verdict") in {"pass", "blocked"}):
        if not matches_request:
            raise VerificationError("release_terminal_receipt_mismatch", "receipt-replay")
        if (isinstance(cleanup, dict)
                and cleanup.get("status") == "retained-for-native-acceptance"):
            return 0
        raise VerificationError("release_terminal_receipt_invalid", "receipt-replay")
    if (not isinstance(cleanup, dict) or cleanup.get("status") not in {"prepared", "incomplete"}
            or not isinstance(completion, dict) or completion.get("state") != "prepared"):
        if receipt.get("verdict") != "in_progress" or receipt.get("stage") != "initialize":
            raise VerificationError("release_existing_receipt_invalid", "receipt-replay")
        if not matches_request:
            raise VerificationError("release_existing_receipt_mismatch", "receipt-replay")
        return None
    if not matches_request:
        raise VerificationError("release_cleanup_journal_mismatch", "cleanup-replay")
    return _resume_cleanup_receipt(path, receipt)
