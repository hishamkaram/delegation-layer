"""Define archive naming and the supported tag and distribution limits."""

from __future__ import annotations

import re

from scripts.acceptance.evidence.source import VerificationError


MAX_ARCHIVE = 256 * 1024 * 1024


TAG_RE = re.compile(r"^v([0-9]+\.[0-9]+\.[0-9]+)$")


def expected_archive(info: dict[str, str], tag: str) -> str:
    match = TAG_RE.fullmatch(tag)
    if match is None:
        raise VerificationError("invalid_release_tag", "validate-tag")
    return f"delegation-layer_{match.group(1)}_{info['os']}_{info['arch']}.tar.gz"
