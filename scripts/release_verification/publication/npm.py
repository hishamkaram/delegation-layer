"""Deliver a checked package once and require confirmed registry identity."""

from __future__ import annotations

from collections.abc import Mapping

from scripts.release_verification.candidate.observations import CandidateArtifact
from scripts.release_verification.candidate.manifest import ArtifactEntry
from scripts.release_verification.candidate.inventory import ArtifactKind
from scripts.release_verification.publication.contract import Delivery
from scripts.release_verification.publication.package import decide_npm
from scripts.release_verification.publication.package import npm_package
from scripts.release_verification.publication.latest import require_latest_delivery
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.fingerprint import bounded_fingerprint
from scripts.release_verification.published.registry import PackageIdentity
from scripts.release_verification.published.package import read_package_bytes
from scripts.release_verification.ports import ConsumerPorts
from scripts.release_verification.publication.registry import STAGE, _Npm, _observe, _latest
from scripts.release_verification.publication.confirmation import _confirm_published


# One publish uploads at most one package of the manifest's largest accepted size.
PUBLISH_TIMEOUT = 600


def deliver_npm(artifact: CandidateArtifact, *, ports: ConsumerPorts, receipt: dict,
                environment: Mapping[str, str], resume_published: bool = False) -> PackageIdentity:
    """Publish the exact candidate TGZ unless the registry holds it; return the confirmed identity.

    ``environment`` is passed to every npm child unchanged and never recorded.
    """
    if not isinstance(artifact, CandidateArtifact) or type(resume_published) is not bool:
        raise VerificationError("candidate_npm_request_invalid", STAGE)
    entry = _package_entry(artifact)
    expected = npm_package(artifact.manifest, read_package_bytes(artifact.payload / entry.path))
    npm = _Npm(ports, receipt, dict(environment), artifact)
    release_commit = artifact.manifest.source.commit
    observed = _observe(npm, "candidate-npm", expected, release_commit)
    if decide_npm(expected=expected, observed=observed, resume_published=resume_published) is Delivery.ACT:
        # decide_npm already refused ACT under resume_published, so this guard is a normal promotion.
        require_latest_delivery(version=expected.version, latest_version=_latest(npm, "candidate-npm-latest"),
                                resume_published=False)
        _require_unchanged(artifact, entry)
        npm.run("candidate-npm-publish", [
            "publish", str(artifact.payload / entry.path), "--access", "public", "--ignore-scripts",
            "--tag", "latest",
        ], timeout=PUBLISH_TIMEOUT)
        return _confirm_published(npm, expected, release_commit)
    if not isinstance(observed, PackageIdentity):
        # Checked narrowing of decide_npm's contract: it skips only a positive identity.
        raise VerificationError("candidate_npm_publish_unconfirmed", STAGE)
    if _latest(npm, "candidate-npm-latest") != expected.version:
        raise VerificationError("candidate_npm_latest_mismatch", STAGE)
    return observed


def _package_entry(artifact: CandidateArtifact) -> ArtifactEntry:
    if not artifact.payload.is_absolute():
        raise VerificationError("candidate_npm_payload_invalid", STAGE)
    (entry,) = (item for item in artifact.manifest.artifacts if item.kind is ArtifactKind.NPM_PACKAGE)
    return entry


def _require_unchanged(artifact: CandidateArtifact, entry: ArtifactEntry) -> None:
    """The TGZ is still the regular, non-symlink file of exactly the manifest's bytes."""
    observed = bounded_fingerprint(artifact.payload / entry.path, entry.size, "candidate_npm_package_changed")
    if (observed.size, observed.sha256) != (entry.size, entry.sha256):
        raise VerificationError("candidate_npm_package_changed", STAGE)
