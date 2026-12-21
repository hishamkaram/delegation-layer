"""Bind the downloaded distribution to its exact checksum entry."""

from __future__ import annotations

from pathlib import Path
import re

from scripts.release_verification.contract import MAX_ARCHIVE
from scripts.acceptance.evidence.source import MAX_OUTPUT
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.inventory import _bounded_children
from scripts.acceptance.evidence.source import _bounded_file_bytes
from scripts.release_verification.fingerprint import bounded_digest


CHECKSUM_RE = re.compile(r"^([0-9a-fA-F]{64})  ([^/\\\r\n]+)$")


def verify_checksum(assets: Path, name: str, receipt: dict) -> Path:
    archive, checksums = assets / name, assets / "checksums.txt"
    if any(path.is_symlink() or not path.is_file() for path in (archive, checksums)):
        others = [item for item in _bounded_children(assets)
                  if item.name.startswith("delegation-layer_") and item.name.endswith(".tar.gz")]
        code = "archive_path_mismatch" if not archive.exists() and others else "release_asset_missing"
        raise VerificationError(code, "locate-assets")
    if archive.stat().st_size > MAX_ARCHIVE:
        raise VerificationError("archive_too_large", "verify-checksum")
    if checksums.stat().st_size > MAX_OUTPUT:
        raise VerificationError("checksum_file_too_large", "verify-checksum")
    try:
        raw = _bounded_file_bytes(checksums, MAX_OUTPUT, "checksum_file_too_large")
    except VerificationError:
        raise VerificationError("checksum_file_too_large", "verify-checksum") from None
    try:
        lines = raw.decode("ascii").splitlines()
    except UnicodeError:
        raise VerificationError("checksum_file_invalid", "verify-checksum") from None
    entries = {}
    for line in lines:
        match = CHECKSUM_RE.fullmatch(line)
        if match is None or match.group(2) in entries:
            raise VerificationError("checksum_file_invalid", "verify-checksum")
        entries[match.group(2)] = match.group(1).lower()
    archive_hash = bounded_digest(archive, MAX_ARCHIVE, "archive_too_large")
    if entries.get(name) != archive_hash:
        raise VerificationError("archive_checksum_mismatch", "verify-checksum")
    receipt["artifact"].update({
        "archive_name": name, "archive_path": str(archive.resolve()), "archive_sha256": archive_hash,
        "checksums_path": str(checksums.resolve()),
        "checksums_sha256": bounded_digest(checksums, MAX_OUTPUT, "checksum_file_too_large"),
    })
    return archive
