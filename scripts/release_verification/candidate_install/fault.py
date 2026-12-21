"""Bounded bootstrap fault records and refusal stage."""

from __future__ import annotations

from scripts.acceptance.evidence.source import VerificationError


STAGE = "candidate-bootstrap"


def _fault(error: BaseException) -> dict[str, object]:
    """The private receipt's record of one original fault; a verifier fault is named by its code."""
    if isinstance(error, VerificationError):
        return {"type": type(error).__name__, "code": error.code}
    return {"type": type(error).__name__, "message": str(error)[-2000:]}
