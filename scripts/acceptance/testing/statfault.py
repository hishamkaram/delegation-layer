"""Scoped, path-specific lstat faults for tests of evidence absence."""

from pathlib import Path
from unittest.mock import patch


def failing_lstat(target: Path, error: OSError):
    """Make only ``target``'s lstat fail, as an unreadable parent or device fault would."""
    original = Path.lstat

    def lstat(path, *args, **kwargs):
        if path == target:
            raise error
        return original(path, *args, **kwargs)

    return patch.object(Path, "lstat", lstat)
