"""Hosted workflow and immutable candidate artifact identity."""

from __future__ import annotations

from dataclasses import dataclass
import re

from scripts.release_verification.candidate.codec import positive_int
from scripts.release_verification.candidate.codec import sha256_hex
from scripts.acceptance.evidence.source import text


# The CI workflow whose distribution job builds and uploads every candidate payload.
CANDIDATE_WORKFLOW_FILE = "ci.yml"


CANDIDATE_WORKFLOW_PATH = ".github/workflows/" + CANDIDATE_WORKFLOW_FILE


REPOSITORY_RE = re.compile(r"^[A-Za-z0-9-]{1,39}/[A-Za-z0-9._-]{1,100}$")


LOCATOR_STAGE = "validate-candidate-locator"


@dataclass(frozen=True)
class CandidateLocator:
    """Artifact identity derived by the loader from GitHub and verified manifest bytes."""

    repository: str
    run_id: int
    run_attempt: int
    artifact_id: int
    artifact_archive_sha256: str
    manifest_sha256: str

    def __post_init__(self) -> None:
        text(self.repository, REPOSITORY_RE, LOCATOR_STAGE)
        for value in (self.run_id, self.run_attempt, self.artifact_id):
            positive_int(value, LOCATOR_STAGE)
        sha256_hex(self.artifact_archive_sha256, LOCATOR_STAGE)
        sha256_hex(self.manifest_sha256, LOCATOR_STAGE)

    @property
    def candidate_id(self) -> str:
        """The candidate key is the digest of its exact manifest bytes."""
        return self.manifest_sha256


def candidate_artifact_name(run_id: int, run_attempt: int) -> str:
    """The hosted payload artifact name the CI job gives one run attempt."""
    return f"development-candidate-{run_id}-{run_attempt}"
