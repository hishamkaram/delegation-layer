"""Prepare private workspace paths without reusing pre-existing files."""

from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path
import os

from scripts.acceptance.evidence.source import VerificationError


def create_private_file(path: Path) -> None:
    """Create one empty owner-only file; an existing path is never reused."""
    try:
        descriptor = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | getattr(os, "O_NOFOLLOW", 0), 0o600)
    except OSError:
        raise VerificationError("published_workspace_invalid", "prepare-workspace") from None
    os.close(descriptor)


@dataclass(frozen=True)
class ConsumerLayout:
    """Private directories below the single owned workspace root."""

    root: Path
    cwd: Path
    home: Path
    cache: Path
    user_npmrc: Path
    global_npmrc: Path
    pack: Path


def prepare_layout(root: Path) -> ConsumerLayout:
    layout = ConsumerLayout(
        root=root, cwd=root / "cwd", home=root / "home", cache=root / "cache",
        user_npmrc=root / "empty-user.npmrc", global_npmrc=root / "empty-global.npmrc",
        pack=root / "pack",
    )
    for directory in (layout.cwd, layout.home, layout.cache, layout.pack):
        directory.mkdir(mode=0o700)
    create_private_file(layout.user_npmrc)
    create_private_file(layout.global_npmrc)
    return layout
