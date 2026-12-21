"""Apply private directory permissions to the selected object, never its replacement."""

import os
from pathlib import Path

from scripts.acceptance.directories.operations import OwnedDirectory, _open_parent_directory
from scripts.acceptance.evidence.validation import require
from scripts.acceptance.paths import operations as paths


def _restrict(descriptor: int, path: Path, label: str) -> None:
    os.fchmod(descriptor, 0o700)
    require(os.fstat(descriptor).st_mode & 0o077 == 0, f"{label} is group/world accessible: {path}")


def restrict_owned(token: OwnedDirectory) -> None:
    """Keep invocation ownership and its parent pin live across the mode change."""
    token.assert_live()
    _restrict(token.directory_fd, token.directory, token.label)
    token.assert_live()


def restrict_directory(path: Path, label: str) -> Path:
    """Hold an existing private directory without claiming deletion authority."""
    require(path.is_dir() and not path.is_symlink(), f"{label} is not a private directory: {path}")
    before = path.stat(follow_symlinks=False)
    descriptor, identity = _open_parent_directory(path.absolute())
    try:
        require(identity == (before.st_dev, before.st_ino), f"{label} changed: {path}")
        _restrict(descriptor, path, label)
        require(os.path.samestat(before, path.stat(follow_symlinks=False)), f"{label} changed: {path}")
        return path.resolve(strict=True)
    finally:
        os.close(descriptor)


def ensure_private_directory(path: Path, label: str, create: bool = False) -> Path:
    paths.reject_tmp(path, label)
    if create:
        path.mkdir(mode=0o700, parents=True, exist_ok=False)
    return restrict_directory(path, label)


def shared_private_directory(path: Path, label: str) -> Path:
    """Prepare a reusable default parent without acquiring deletion rights to it or its ancestors."""
    paths.reject_tmp(path, label)
    require(not path.is_symlink(), f"{label} is a symlink: {path}")
    path.mkdir(mode=0o700, parents=True, exist_ok=True)
    return restrict_directory(path, label)
