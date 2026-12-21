"""Hash only bounded release archive and source inputs after path validation."""

from __future__ import annotations

from pathlib import Path

from scripts.acceptance.evidence.source import _reject_parent_components, _reject_symlink_components
from scripts.acceptance.evidence.bounded_files import BoundedReadError
from scripts.acceptance.evidence.bounded_files import FileFingerprint
from scripts.acceptance.evidence.bounded_files import fingerprint_bounded_regular_file
from scripts.acceptance.evidence.source import VerificationError


def bounded_fingerprint(path: Path, limit: int, code: str) -> FileFingerprint:
    """Return the size and SHA-256 of one bounded regular file without holding its bytes.

    The path guards and the pinned read are those of ``_bounded_file_bytes``; only
    the read's sink differs, so memory is bounded by the read chunk size, O(chunk), never the
    file's size, and every refusal keeps its identity.
    """
    _reject_parent_components(path, code)
    _reject_symlink_components(path, code)
    try:
        return fingerprint_bounded_regular_file(path, limit)
    except BoundedReadError:
        raise VerificationError(code, "bounded-read") from None


def bounded_digest(path: Path, limit: int, code: str = "file_too_large") -> str:
    return bounded_fingerprint(path, limit, code).sha256
