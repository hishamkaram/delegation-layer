"""Require clean, matching Go VCS settings on candidate binaries."""

from __future__ import annotations

import re

from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.candidate_build.plan import STAGE


# Binaries built from this module; their Go VCS stamp must name the built commit.
VCS_STAMPED_BINARIES = ("delegate", "delegate-run")


_VCS_SETTING = re.compile(rb"^\tbuild\t(vcs\.[a-z.]+)=(.*)$", re.MULTILINE)


def require_vcs_identity(go_version_output: bytes, commit: str) -> None:
    """Require the binary's own Go VCS stamp: the built commit, unmodified."""
    settings: dict[str, bytes] = {}
    for key, value in _VCS_SETTING.findall(go_version_output):
        if key.decode("ascii") in settings:
            raise VerificationError("go_vcs_stamp_invalid", STAGE)
        settings[key.decode("ascii")] = value
    if settings.get("vcs.revision") != commit.encode("ascii"):
        raise VerificationError("go_vcs_revision_mismatch", STAGE)
    if settings.get("vcs.modified") != b"false":
        raise VerificationError("go_vcs_modified", STAGE)
