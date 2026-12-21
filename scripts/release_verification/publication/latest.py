"""Guard latest-version progression and idempotent resumes."""

from __future__ import annotations

from scripts.release_verification.candidate.codec import VERSION_RE
from scripts.acceptance.evidence.source import text
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.publication.contract import STAGE, Absent


def _version_key(value: object) -> tuple[int, int, int]:
    """Numeric order of a canonical three-component version; ``0.9.0`` precedes ``0.10.0``."""
    major, minor, patch = text(value, VERSION_RE, STAGE).split(".")
    return int(major), int(minor), int(patch)


def require_latest_delivery(*, version: str, latest_version: str | Absent, resume_published: bool) -> None:
    """Refuse delivering ``version`` unless it is, or becomes, the latest published release.

    ``latest_version`` is the version of the destination's latest published
    release, or ``Absent.ABSENT`` when a successful read found none. Normal
    promotion requires a strictly newer version. ``resume_published`` asserts
    that ``decide_release`` already found the complete matching published
    release, so the only accepted latest is that same version; this function
    does not verify that assertion. An older version is always refused.
    """
    if type(resume_published) is not bool:
        raise VerificationError("candidate_field_invalid", STAGE)
    candidate = _version_key(version)
    latest = None if latest_version is Absent.ABSENT else _version_key(latest_version)
    if resume_published:
        if latest != candidate:
            raise VerificationError("candidate_version_resume_not_latest", STAGE)
        return
    if latest is not None and candidate <= latest:
        raise VerificationError("candidate_version_not_newer", STAGE)
