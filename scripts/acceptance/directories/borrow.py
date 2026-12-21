"""Pin an existing nested capture root for use without claiming its cleanup."""

from contextlib import contextmanager
import os
from pathlib import Path

from scripts.acceptance.directories.operations import OwnedDirectory
from scripts.acceptance.directories.policy import require
from scripts.acceptance.directories.operations import _open_parent_directory


@contextmanager
def borrow_capture_root(path, expected_identity):
    """Borrow the driver's pinned capture child while its managed fixture lives.

    FixtureLifetime remains the directory owner and waits for canonical task
    closure before deletion. The borrower only writes captures and closes pins.
    """
    path = Path(path)
    parent_fd, parent_identity = _open_parent_directory(path.parent)
    directory_fd = -1
    try:
        directory_fd = os.open(path.name, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=parent_fd)
        observed = os.fstat(directory_fd)
        require((observed.st_dev, observed.st_ino) == tuple(expected_identity), "borrowed capture identity changed")
        borrowed = OwnedDirectory("borrowed nested captures", path, path.parent, tuple(expected_identity),
                                  parent_identity, parent_fd, directory_fd)
    except BaseException:
        try:
            if directory_fd >= 0:
                os.close(directory_fd)
        finally:
            os.close(parent_fd)
        raise
    try:
        borrowed.assert_live()
        yield borrowed
    except BaseException as primary:
        borrowed.consume(primary=primary)
        raise
    else:
        borrowed.consume()
