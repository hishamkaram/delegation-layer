"""Exact tap formula identity and conditional update decision."""

from __future__ import annotations

from dataclasses import dataclass

from scripts.acceptance.evidence.digests import sha
from scripts.release_verification.candidate.inventory import ArtifactKind
from scripts.release_verification.candidate.manifest import CandidateManifest
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.published.skill import git_blob_sha
from scripts.release_verification.publication.contract import STAGE, Absent, Delivery, _entry


@dataclass(frozen=True)
class TapFormula:
    """The tap's current formula file and its Git blob name, as read by a successful request."""

    content: bytes
    blob_sha: str

    def __post_init__(self) -> None:
        if not isinstance(self.content, bytes) or git_blob_sha(self.content) != self.blob_sha:
            raise VerificationError("candidate_tap_observation_invalid", STAGE)


@dataclass(frozen=True)
class TapPlan:
    """``base_blob_sha`` is the compare-and-swap precondition of a replacement; None creates the file."""

    action: Delivery
    base_blob_sha: str | None


def decide_tap(*, manifest: CandidateManifest, formula: bytes, observed: TapFormula | Absent) -> TapPlan:
    """Write the exact candidate formula bytes unless the tap already holds them.

    Tap completion stays allowed under ``resume_published``.
    """
    if sha(formula) != _entry(manifest, ArtifactKind.HOMEBREW_FORMULA).sha256:
        raise VerificationError("candidate_formula_digest_mismatch", STAGE)
    if observed is Absent.ABSENT:
        return TapPlan(action=Delivery.ACT, base_blob_sha=None)
    if observed.content == formula:
        return TapPlan(action=Delivery.SKIP, base_blob_sha=None)
    return TapPlan(action=Delivery.ACT, base_blob_sha=observed.blob_sha)
