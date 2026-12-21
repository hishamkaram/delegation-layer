"""Require an exact set of names and byte identities."""

from __future__ import annotations

from scripts.acceptance.evidence.source import VerificationError


def compare_hashes(expected: dict[str, str], observed: dict[str, str], code: str, stage: str) -> None:
    """Require exactly the same names and digests; extra and missing names both fail."""
    if expected != observed:
        raise VerificationError(code, stage)
