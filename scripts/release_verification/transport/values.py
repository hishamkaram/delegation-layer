"""Require string-keyed records and positive identifiers in GitHub data."""

from __future__ import annotations

from scripts.acceptance.evidence.source import VerificationError


def object_value(value: object, stage: str) -> dict[str, object]:
    if not isinstance(value, dict) or any(not isinstance(key, str) for key in value):
        raise VerificationError("github_object_invalid", stage)
    return value


def positive_id(value: object, stage: str) -> int:
    if type(value) is not int or value <= 0:
        raise VerificationError("github_id_invalid", stage)
    return value
