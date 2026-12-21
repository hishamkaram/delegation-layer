"""Load one hosted candidate by immutable ID and bind observations to its payload."""

from __future__ import annotations

import os
from pathlib import Path
import stat
from typing import BinaryIO

from scripts.release_verification.candidate.codec import positive_int
from scripts.release_verification.candidate.locator import CandidateLocator
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.transport.github import GitHubClient
from scripts.release_verification.candidate.observations import STAGE, CandidateArtifact
from scripts.release_verification.candidate.hosted import _observe_repository, _observe_workflow, _observe_artifact, _observe_attempt
from scripts.release_verification.candidate.payload import _verify_payload


def load_candidate_artifact(client: GitHubClient, artifact_id: int, *, repository: str, container: Path,
                            payload: Path) -> CandidateArtifact:
    """Load an immutable artifact ID, deriving its run and producer attempt from GitHub."""
    _require_empty_payload(payload, container)
    positive_int(artifact_id, STAGE)
    repository_id = _observe_repository(client, repository)
    workflow = _observe_workflow(client, repository)
    artifact, producer_attempt = _observe_artifact(client, repository, artifact_id, repository_id)
    attempt = _observe_attempt(client, repository, artifact.run_id, repository_id, workflow)
    if artifact.head_sha != attempt.head_sha or producer_attempt > attempt.run_attempt:
        raise VerificationError("candidate_source_mismatch", STAGE)
    download = client.download_artifact(repository, artifact_id, container, limit=artifact.size)
    if (download.size, download.sha256) != (artifact.size, artifact.sha256):
        raise VerificationError("candidate_container_mismatch", STAGE)
    with _open_container(container) as raw:
        _require_container(raw, download.size)
        manifest, manifest_digest = _verify_payload(raw, head_sha=attempt.head_sha, payload=payload)
    locator = CandidateLocator(repository=repository, run_id=artifact.run_id, run_attempt=producer_attempt,
                               artifact_id=artifact_id, artifact_archive_sha256=artifact.sha256,
                               manifest_sha256=manifest_digest)
    return CandidateArtifact(
        locator=locator, manifest=manifest, repository_id=repository_id, workflow=workflow,
        attempt=attempt, artifact=artifact, container=download, payload=payload)


def _require_empty_payload(payload: Path, container: Path) -> None:
    try:
        is_directory = stat.S_ISDIR(payload.lstat().st_mode)
        with os.scandir(payload) as entries:
            empty = next(entries, None) is None
    except OSError:
        raise VerificationError("candidate_payload_directory_invalid", STAGE) from None
    if not is_directory or not empty or container.absolute().parent == payload.absolute():
        raise VerificationError("candidate_payload_directory_invalid", STAGE)


def _no_follow(path: str, flags: int) -> int:
    return os.open(path, flags | getattr(os, "O_NOFOLLOW", 0))


def _open_container(container: Path) -> BinaryIO:
    try:
        return open(container, "rb", opener=_no_follow)
    except OSError:
        raise VerificationError("candidate_container_unreadable", STAGE) from None


def _require_container(raw: BinaryIO, size: int) -> None:
    """The opened file is still the regular file of exactly the downloaded size."""
    try:
        metadata = os.fstat(raw.fileno())
    except OSError:
        raise VerificationError("candidate_container_unreadable", STAGE) from None
    if not stat.S_ISREG(metadata.st_mode) or metadata.st_size != size:
        raise VerificationError("candidate_container_changed", STAGE)
