"""Compute missing mutations from a fully observed GitHub release."""

from __future__ import annotations

from dataclasses import dataclass

from scripts.acceptance.evidence.source import HEX_SHA256
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.publication.contract import STAGE, ReleaseSubject, Absent, _refuse_resume_mutation
from scripts.release_verification.publication.body import release_body, release_body_matches


@dataclass(frozen=True)
class ReleaseAsset:
    """One listed release asset and the digest of its bytes."""

    name: str
    sha256: str

    def __post_init__(self) -> None:
        if (not isinstance(self.name, str) or not self.name
                or not isinstance(self.sha256, str) or HEX_SHA256.fullmatch(self.sha256) is None):
            raise VerificationError("candidate_release_observation_invalid", STAGE)


@dataclass(frozen=True)
class ObservedRelease:
    """The release for the candidate tag as returned by a successful read.

    ``target_commit`` is the commit the release names: a draft's
    ``target_commitish`` or a published release's resolved tag commit.
    ``assets`` is the complete listing and ``body`` the release text as read.
    """

    tag: str
    target_commit: str
    draft: bool
    prerelease: bool
    assets: tuple[ReleaseAsset, ...]
    body: str

    def __post_init__(self) -> None:
        names = [asset.name for asset in self.assets if isinstance(asset, ReleaseAsset)]
        if (not isinstance(self.tag, str) or not isinstance(self.target_commit, str)
                or not isinstance(self.draft, bool) or not isinstance(self.prerelease, bool)
                or not isinstance(self.assets, tuple) or len(names) != len(self.assets)
                or len(set(names)) != len(names) or not isinstance(self.body, str)):
            raise VerificationError("candidate_release_observation_invalid", STAGE)


@dataclass(frozen=True)
class ReleasePlan:
    """Remaining release steps; ``publish`` runs only after uploads and the npm step."""

    create_draft: bool
    upload: tuple[str, ...]
    publish: bool

    @property
    def complete(self) -> bool:
        return not (self.create_draft or self.upload or self.publish)


def decide_release(*, promotion: ReleaseSubject, observed: ObservedRelease | Absent,
                   resume_published: bool) -> ReleasePlan:
    """Complete only missing assets of a matching release; refuse any other difference.

    A release whose body ``release_body_matches`` refuses is a different
    release, whether draft or published; it is never rewritten.
    """
    expected = {subject.name: subject.sha256 for subject in promotion.subjects}
    if observed is Absent.ABSENT:
        _refuse_resume_mutation(resume_published)
        return ReleasePlan(create_draft=True, upload=tuple(expected), publish=True)
    if (observed.tag, observed.prerelease) != (promotion.manifest.build_tag, False):
        raise VerificationError("candidate_release_identity_mismatch", STAGE)
    if observed.target_commit != promotion.manifest.source.commit:
        raise VerificationError("candidate_release_target_mismatch", STAGE)
    if not release_body_matches(observed.body, release_body(promotion)):
        raise VerificationError("candidate_release_body_mismatch", STAGE)
    present = {asset.name: asset.sha256 for asset in observed.assets}
    if not set(present) <= set(expected):
        raise VerificationError("candidate_release_asset_unexpected", STAGE)
    if any(expected[name] != digest for name, digest in present.items()):
        raise VerificationError("candidate_release_asset_conflict", STAGE)
    missing = tuple(name for name in expected if name not in present)
    if not observed.draft:
        if missing:
            raise VerificationError("candidate_release_published_incomplete", STAGE)
        return ReleasePlan(create_draft=False, upload=(), publish=False)
    _refuse_resume_mutation(resume_published)
    return ReleasePlan(create_draft=False, upload=missing, publish=True)
