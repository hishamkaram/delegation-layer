"""Shared delivery outcomes, promotion identity and resume policy."""

from __future__ import annotations

from dataclasses import dataclass
from enum import Enum

from scripts.acceptance.evidence.digests import sha
from scripts.release_verification.candidate.inventory import MANIFEST_PATH
from scripts.release_verification.candidate.manifest import ArtifactEntry
from scripts.release_verification.candidate.inventory import ArtifactKind
from scripts.release_verification.candidate.locator import CandidateLocator
from scripts.release_verification.candidate.manifest import CandidateManifest
from scripts.release_verification.candidate.encoding import encode_manifest
from scripts.release_verification.candidate.inventory import payload_paths
from scripts.acceptance.evidence.source import VerificationError


STAGE = "decide-candidate-delivery"


@dataclass(frozen=True)
class ReleaseFile:
    name: str
    sha256: str


@dataclass(frozen=True)
class ReleaseSubject:
    """The exact distribution and its observed CI artifact identity."""
    locator: CandidateLocator
    manifest: CandidateManifest

    def __post_init__(self) -> None:
        if (not isinstance(self.locator, CandidateLocator) or not isinstance(self.manifest, CandidateManifest)
                or sha(encode_manifest(self.manifest)) != self.locator.manifest_sha256):
            raise VerificationError("distribution_subject_mismatch", STAGE)

    @property
    def subjects(self) -> tuple[ReleaseFile, ...]:
        digests = {entry.path: entry.sha256 for entry in self.manifest.artifacts}
        digests[MANIFEST_PATH] = self.locator.manifest_sha256
        return tuple(ReleaseFile(name, digests[name]) for name in payload_paths(self.manifest.version))


class Absent(Enum):
    """The destination explicitly answered that the object does not exist.

    Only I/O that parsed that explicit answer may supply it.
    """

    ABSENT = "absent"


class Delivery(Enum):
    SKIP = "skip"
    ACT = "act"


def _refuse_resume_mutation(resume_published: bool) -> None:
    """``resume_published`` finishes delivery without any npm or GitHub-release mutation."""
    if resume_published:
        raise VerificationError("candidate_resume_mutation_refused", STAGE)


def _entry(manifest: CandidateManifest, kind: ArtifactKind) -> ArtifactEntry:
    (entry,) = (item for item in manifest.artifacts if item.kind is kind)
    return entry
