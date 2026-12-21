"""Own atomic release receipt publication, locking and bounded receipt reads."""

from __future__ import annotations

from contextlib import AbstractContextManager
from pathlib import Path
import hashlib
import json

from scripts.acceptance.evidence import publication
from scripts.acceptance.evidence.source import _bounded_file_bytes, _reject_parent_components, _reject_symlink_components
from scripts.acceptance.directories.exclusive import file_lock
from scripts.release_verification.receipt import MAX_RELEASE_RECEIPT_BYTES
from scripts.acceptance.evidence.source import VerificationError


def write_receipt(path: Path, receipt: dict, *, max_bytes: int = MAX_RELEASE_RECEIPT_BYTES) -> None:
    data = (json.dumps(receipt, sort_keys=True, separators=(",", ":"), allow_nan=False) + "\n").encode()
    if len(data) > max_bytes:
        raise VerificationError("receipt_too_large", "write-receipt")
    _reject_parent_components(path, "unsafe_receipt_path")
    _reject_symlink_components(path, "unsafe_receipt_path")
    path.parent.mkdir(parents=True, exist_ok=True)
    try:
        publication.publish(path, data, rename=publication.replace, suffix=".tmp",
                            directory_error=VerificationError("receipt_directory_sync_failed", "write-receipt"))
    except publication.IdentityChanged as error:
        raise VerificationError("unsafe_receipt_path", "write-receipt") from error


def receipt_lock(path: Path) -> AbstractContextManager[None]:
    """Serialize one release receipt from replay through terminal publication."""
    _reject_parent_components(path, "unsafe_receipt_path")
    _reject_symlink_components(path, "unsafe_receipt_path")
    path.parent.mkdir(parents=True, exist_ok=True)
    _reject_symlink_components(path.parent, "unsafe_receipt_path")
    return file_lock(path.with_name("." + path.name + ".lock"))


def read_receipt(path: Path, *, max_bytes: int = MAX_RELEASE_RECEIPT_BYTES) -> tuple[dict, str]:
    try:
        data = _bounded_file_bytes(path, max_bytes, "archive_receipt_invalid")
        value = json.loads(data)
    except VerificationError as error:
        code = "archive_receipt_missing_or_invalid" if not path.exists() else "archive_receipt_invalid"
        raise VerificationError(code, "read-archive-receipt") from error
    except (UnicodeError, json.JSONDecodeError, RecursionError):
        raise VerificationError("archive_receipt_missing_or_invalid", "read-archive-receipt") from None
    if not isinstance(value, dict) or value.get("schema_version") != 1:
        raise VerificationError("archive_receipt_invalid", "read-archive-receipt")
    return value, hashlib.sha256(data).hexdigest()
