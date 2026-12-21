"""Require one exact line from a package manager."""

from __future__ import annotations

from scripts.acceptance.evidence.source import VerificationError


def parse_single_line(raw: bytes, *, code: str, stage: str) -> str:
    """Return the one non-blank UTF-8 line of a command's output; anything else fails with ``code``.

    Empty or blank output, undecodable bytes and any second line are refused, so a caller never
    takes the first line of a reply it did not fully accept.
    """
    try:
        lines = raw.decode("utf-8").splitlines()
    except UnicodeError:
        raise VerificationError(code, stage) from None
    if len(lines) != 1 or not lines[0].strip():
        raise VerificationError(code, stage)
    return lines[0]
