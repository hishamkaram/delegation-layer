"""Check tap input bytes and the private request workspace before submission."""

from __future__ import annotations

from pathlib import Path
import stat

from scripts.acceptance.evidence.bounded_files import BoundedReadError
from scripts.acceptance.evidence.bounded_files import read_bounded_regular_file
from scripts.acceptance.evidence.digests import sha
from scripts.release_verification.candidate.manifest import ArtifactEntry
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.fingerprint import bounded_fingerprint
from scripts.release_verification.publication.branch import STAGE


def _require_work_directory(path: Path, payload: Path) -> None:
    """An absolute, canonical request-body directory outside the payload."""
    try:
        canonical = isinstance(path, Path) and path.is_absolute() and path.resolve(strict=True) == path
        directory = canonical and stat.S_ISDIR(path.lstat().st_mode)
    except OSError:
        raise VerificationError("candidate_tap_path_invalid", STAGE) from None
    if not directory or path.is_relative_to(payload) or payload.is_relative_to(path):
        raise VerificationError("candidate_tap_path_invalid", STAGE)


def _formula_bytes(path: Path, entry: ArtifactEntry) -> bytes:
    """The payload formula, only while it still holds exactly the manifest's bytes.

    The fingerprint owner refuses a linked path; the bytes returned are the ones hashed here.
    """
    bounded_fingerprint(path, entry.size, "candidate_tap_formula_mismatch")
    try:
        data = read_bounded_regular_file(path, entry.size)
    except BoundedReadError:
        raise VerificationError("candidate_tap_formula_mismatch", STAGE) from None
    if len(data) != entry.size or sha(data) != entry.sha256:
        raise VerificationError("candidate_tap_formula_mismatch", STAGE)
    return data
