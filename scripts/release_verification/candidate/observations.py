"""Immutable evidence from the candidate loader."""

from __future__ import annotations

from dataclasses import asdict, dataclass
from pathlib import Path

from scripts.release_verification.candidate.locator import CandidateLocator
from scripts.release_verification.candidate.manifest import CandidateManifest
from scripts.release_verification.candidate.inventory import payload_paths
from scripts.release_verification.transport.github import ArtifactDownload


STAGE = "load-candidate-artifact"


@dataclass(frozen=True)
class WorkflowObservation:
    """The canonical CI workflow descriptor as observed; its state is recorded, never gated."""

    id: int
    path: str
    state: str


@dataclass(frozen=True)
class AttemptObservation:
    """The exact run attempt; its path, status and conclusion are recorded, never gated."""

    run_id: int
    run_attempt: int
    workflow_id: int
    head_sha: str
    path: str
    status: str | None
    conclusion: str | None


@dataclass(frozen=True)
class ArtifactObservation:
    """The exact hosted artifact; ``sha256`` is its container digest."""

    id: int
    name: str
    size: int
    sha256: str
    run_id: int
    head_sha: str


@dataclass(frozen=True)
class CandidateArtifact:
    """A loaded candidate: observed facts and the verified payload directory."""

    locator: CandidateLocator
    manifest: CandidateManifest
    repository_id: int
    workflow: WorkflowObservation
    attempt: AttemptObservation
    artifact: ArtifactObservation
    container: ArtifactDownload
    payload: Path

    def observation_record(self) -> dict[str, object]:
        """Return a fresh JSON-compatible record of the observed facts."""
        return {
            "candidate_id": self.locator.candidate_id, "repository": self.locator.repository,
            "repository_id": self.repository_id, "version": self.manifest.version,
            "source_commit": self.manifest.source.commit, "workflow": asdict(self.workflow),
            "attempt": asdict(self.attempt), "artifact": asdict(self.artifact),
            "container": {"path": str(self.container.path), "size": self.container.size,
                          "sha256": self.container.sha256},
            "payload": {"path": str(self.payload), "files": list(payload_paths(self.manifest.version))},
        }
