"""Choose a short local socket parent and protect platform-owned supervisor roots."""

import os
from pathlib import Path
import sys

from scripts.acceptance.directories.operations import _open_parent_directory
from scripts.acceptance.directories.privacy import restrict_directory
from scripts.acceptance.evidence.validation import require
from scripts.acceptance.paths import operations as paths


def socket_parent() -> Path:
    """Local fixtures need space for socket suffixes below the private directory."""
    return Path.home().resolve(strict=True)


def pueue_parent_for_platform(platform: str, home: Path) -> Path:
    """Live provider evidence must stay outside provider temporary roots."""
    return Path("/Users/Shared") if platform == "darwin" else home / ".dl-acceptance"


PUEUE_PARENT = pueue_parent_for_platform(sys.platform, Path.home())


def prepare_parent(parent: Path) -> Path:
    """Borrow the Darwin parent unchanged. Only the dedicated Linux parent is private."""
    paths.reject_tmp(parent, "private supervisor parent")
    require(not parent.is_symlink(), f"private supervisor parent is not a private directory: {parent}")
    if not parent.exists():
        parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    require(parent.is_dir() and parent.resolve(strict=True) == parent,
            f"private supervisor parent is not a canonical directory: {parent}")
    if sys.platform != "darwin":
        return restrict_directory(parent, "private supervisor parent")
    before = parent.stat(follow_symlinks=False)
    descriptor, identity = _open_parent_directory(parent)
    try:
        require(identity == (before.st_dev, before.st_ino), f"supervisor parent changed: {parent}")
        require(os.path.samestat(before, parent.stat(follow_symlinks=False)),
                f"supervisor parent changed: {parent}")
    finally:
        os.close(descriptor)
    return parent
