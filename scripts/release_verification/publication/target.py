"""Expected repository, tag, merge commit and release payload identity."""

from __future__ import annotations

from collections.abc import Mapping
from dataclasses import dataclass

from scripts.release_verification.candidate.inventory import MANIFEST_PATH
from scripts.release_verification.candidate.encoding import encode_manifest
from scripts.release_verification.publication.contract import ReleaseSubject
from scripts.acceptance.evidence.source import VerificationError


STAGE = "deliver-candidate-github"


@dataclass(frozen=True)
class _Target:
    """Where and what one promotion delivers; ``files`` maps each payload name to (size, sha256)."""

    repo: str
    version: str
    tag: str
    merged_commit: str
    files: Mapping[str, tuple[int, str]]


def _target(promotion: ReleaseSubject) -> _Target:
    if not isinstance(promotion, ReleaseSubject):
        raise VerificationError("candidate_delivery_promotion_invalid", STAGE)
    files = {entry.path: (entry.size, entry.sha256) for entry in promotion.manifest.artifacts}
    files[MANIFEST_PATH] = (len(encode_manifest(promotion.manifest)), promotion.locator.manifest_sha256)
    return _Target(repo=promotion.locator.repository, version=promotion.manifest.version,
                   tag=promotion.manifest.build_tag, merged_commit=promotion.manifest.source.commit, files=files)
