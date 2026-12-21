"""Hold the exact advisory-lock descriptor until its protected work settles."""

from collections.abc import Generator
from contextlib import contextmanager
import fcntl
import os
from pathlib import Path
import stat

from scripts.acceptance.descriptors import close_owned, closing_owned
from scripts.acceptance.directories.operations import _open_parent_directory
from scripts.acceptance.directories.policy import require


def _acquire(path: Path) -> int:
    path = path.absolute()
    require(path.name not in ("", ".", "..") and ".." not in path.parts,
            "exclusive lock path is invalid")
    parent_fd, _ = _open_parent_directory(path.parent)
    descriptor = -1
    try:
        with closing_owned(parent_fd):
            flags = os.O_RDWR | os.O_CREAT | getattr(os, "O_CLOEXEC", 0) | getattr(os, "O_NOFOLLOW", 0)
            descriptor = os.open(path.name, flags, 0o600, dir_fd=parent_fd)
            current = os.fstat(descriptor)
            visible = os.stat(path.name, dir_fd=parent_fd, follow_symlinks=False)
            require(stat.S_ISREG(current.st_mode) and not stat.S_ISLNK(visible.st_mode)
                    and (current.st_dev, current.st_ino) == (visible.st_dev, visible.st_ino),
                    "exclusive lock file is unsafe")
            fcntl.flock(descriptor, fcntl.LOCK_EX)
        return descriptor
    except BaseException as primary:
        close_owned(descriptor, primary=primary)
        raise


@contextmanager
def file_lock(path: Path) -> Generator[None, None, None]:
    """Acquire and release an exclusive lock without masking a caller failure."""
    descriptor = _acquire(path)
    with closing_owned(descriptor):
        try:
            yield
        except BaseException as primary:
            try:
                fcntl.flock(descriptor, fcntl.LOCK_UN)
            except BaseException as cleanup:
                primary.add_note(f"file unlock failed: {cleanup}")
            raise
        fcntl.flock(descriptor, fcntl.LOCK_UN)
