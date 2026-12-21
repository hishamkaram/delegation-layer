"""Require a canonical work directory and the exact candidate bytes before mutation."""

from __future__ import annotations

import os
from pathlib import Path
import stat

from scripts.release_verification.candidate.observations import CandidateArtifact
from scripts.release_verification.candidate.inventory import PAYLOAD_MEMBER_COUNT
from scripts.release_verification.publication.contract import ReleaseSubject
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.fingerprint import bounded_fingerprint
from scripts.release_verification.publication.target import STAGE, _Target


def _canonical_directory(path: Path) -> None:
    """An absolute directory path with no symlink or relative component anywhere."""
    try:
        canonical = isinstance(path, Path) and path.is_absolute() and path.resolve(strict=True) == path
        directory = canonical and stat.S_ISDIR(path.lstat().st_mode)
    except OSError:
        raise VerificationError("candidate_delivery_path_invalid", STAGE) from None
    if not directory:
        raise VerificationError("candidate_delivery_path_invalid", STAGE)


def _require_artifact(promotion: ReleaseSubject, artifact: CandidateArtifact, target: _Target,
                      work_directory: Path) -> None:
    """Bind the loaded payload to the promotion and check every exact byte before any request."""
    if (not isinstance(artifact, CandidateArtifact) or artifact.locator != promotion.locator
            or artifact.manifest != promotion.manifest):
        raise VerificationError("candidate_delivery_artifact_mismatch", STAGE)
    payload = artifact.payload
    _canonical_directory(payload)
    _canonical_directory(work_directory)
    if payload.is_relative_to(work_directory) or work_directory.is_relative_to(payload):
        raise VerificationError("candidate_delivery_directories_overlap", STAGE)
    names: list[str] = []
    try:
        with os.scandir(payload) as entries:
            for entry in entries:
                names.append(entry.name)
                if len(names) > PAYLOAD_MEMBER_COUNT:
                    break
    except OSError:
        raise VerificationError("candidate_delivery_path_invalid", STAGE) from None
    if sorted(names) != sorted(target.files):
        raise VerificationError("candidate_delivery_payload_inventory_mismatch", STAGE)
    for name, expected in target.files.items():
        _require_payload_file(payload, name, expected)


def _require_payload_file(payload: Path, name: str, expected: tuple[int, str]) -> None:
    """The named regular, non-symlink file still holds exactly the manifest's bytes."""
    size, digest = expected
    observed = bounded_fingerprint(payload / name, size, "candidate_delivery_payload_mismatch")
    if (observed.size, observed.sha256) != (size, digest):
        raise VerificationError("candidate_delivery_payload_mismatch", STAGE)
