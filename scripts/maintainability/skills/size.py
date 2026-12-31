"""Keep every published skill file within what the install check can read."""

from __future__ import annotations

from pathlib import Path

from scripts.acceptance.evidence.source import MAX_OUTPUT
from scripts.release_verification.published.skill import SKILL_SOURCE_PREFIX


def validate_sizes(root: Path) -> list[str]:
    """Report published skill files that the candidate install check would refuse."""
    errors = []
    for path in sorted((root / SKILL_SOURCE_PREFIX).rglob("*")):
        if path.is_symlink() or not path.is_file():
            continue
        size = path.stat().st_size
        if size > MAX_OUTPUT:
            errors.append(f"{path}: {size} bytes; a published skill file has at most {MAX_OUTPUT}")
    return errors
