"""Require the exact binary role set in an installation directory."""

from __future__ import annotations

from pathlib import Path

from scripts.release_verification.installation import BINARIES
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.inventory import _bounded_children


def require_exact_binaries(directory: Path) -> None:
    """The installer must publish exactly the four release binaries and nothing else."""
    if directory.is_symlink() or not directory.is_dir():
        raise VerificationError("installed_binaries_invalid", "inspect-binaries")
    if {child.name for child in _bounded_children(directory)} != set(BINARIES):
        raise VerificationError("installed_binaries_unexpected_entries", "inspect-binaries")
