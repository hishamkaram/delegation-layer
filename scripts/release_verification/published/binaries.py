"""Require the exact binary role set in an installation directory."""

from __future__ import annotations

from pathlib import Path

from scripts.release_verification.installation import BINARIES
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.inventory import _bounded_children


def require_exact_binaries(directory: Path, *, home: Path, version: str) -> Path:
    """Validate the direct setup layout or all four links to one managed release."""
    if directory.is_symlink() or not directory.is_dir():
        raise VerificationError("installed_binaries_invalid", "inspect-binaries")
    entries = {child.name for child in _bounded_children(directory)}
    if entries == set(BINARIES):
        return directory
    current = directory / ".delegate-current"
    if entries != {*BINARIES, current.name} or not current.is_symlink():
        raise VerificationError("installed_binaries_unexpected_entries", "inspect-binaries")
    parent = home / ".local/share/delegation-layer/installations/shell/releases"
    try:
        selected = current.readlink()
        if (selected.parent != parent or not selected.name.startswith(version + "-")
                or selected.resolve(strict=True) != selected or not selected.is_dir()
                or {child.name for child in _bounded_children(selected)} != set(BINARIES)
                or any((directory / role).readlink() != current / role for role in BINARIES)):
            raise VerificationError("installed_binaries_invalid", "inspect-binaries")
    except (OSError, RuntimeError):
        raise VerificationError("installed_binaries_invalid", "inspect-binaries") from None
    return selected
