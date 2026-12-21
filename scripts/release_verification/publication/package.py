"""Exact npm package identity and publication decision."""

from __future__ import annotations

from dataclasses import dataclass

from scripts.acceptance.evidence.digests import sha
from scripts.release_verification.candidate.inventory import ArtifactKind
from scripts.release_verification.candidate.manifest import CandidateManifest
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.published.registry import NPM_PACKAGE
from scripts.release_verification.published.registry import PackageIdentity
from scripts.release_verification.published.registry import npm_integrity
from scripts.release_verification.published.registry import npm_shasum
from scripts.release_verification.publication.contract import STAGE, Absent, Delivery, _refuse_resume_mutation, _entry


@dataclass(frozen=True)
class NpmPackage:
    """The registry identity of the exact candidate TGZ, derived from its bytes."""

    version: str
    integrity: str
    shasum: str


def npm_package(manifest: CandidateManifest, data: bytes) -> NpmPackage:
    if sha(data) != _entry(manifest, ArtifactKind.NPM_PACKAGE).sha256:
        raise VerificationError("candidate_npm_package_digest_mismatch", STAGE)
    return NpmPackage(version=manifest.version, integrity=npm_integrity(data), shasum=npm_shasum(data))


def decide_npm(*, expected: NpmPackage, observed: PackageIdentity | Absent,
               resume_published: bool) -> Delivery:
    """Decide from a ``parse_npm_view`` identity; that parser owns the registry ``gitHead`` rule."""
    if observed is Absent.ABSENT:
        _refuse_resume_mutation(resume_published)
        return Delivery.ACT
    if (observed.name, observed.version) != (NPM_PACKAGE, expected.version):
        raise VerificationError("candidate_npm_identity_mismatch", STAGE)
    if (observed.integrity, observed.shasum) != (expected.integrity, expected.shasum):
        raise VerificationError("candidate_npm_conflict", STAGE)
    return Delivery.SKIP
