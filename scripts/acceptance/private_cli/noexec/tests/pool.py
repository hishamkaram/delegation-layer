"""Controlled private pools and exact legacy identity markers."""

from contextlib import contextmanager
import os
from pathlib import Path
import stat
from unittest.mock import patch


# Go's verifiedexec pool marker: its file name and the exact mode privatestat.Check accepts.
POOL_MARKER_NAME = ".identity"
POOL_MARKER_MODE = 0o600
# The mode verifiedexec creates pool root, views and owner directories with; Go
# accepts any mode without group or world bits.
POOL_DIRECTORY_MODE = 0o700


def create_private_pool_directory(path, mode=POOL_DIRECTORY_MODE):
    """Create a pool root, views or owner directory and its missing parents; give it mode, private by default."""
    path = Path(path)
    path.mkdir(parents=True)
    path.chmod(mode)
    return path


@contextmanager
def reported_as_another_user(path):
    """Report path's lstat with another owner, which a test cannot chown; every other path keeps its metadata."""
    real_lstat = Path.lstat
    target = Path(path)

    def lstat(self):
        info = real_lstat(self)
        if self != target:
            return info
        fields = list(info[:10])
        fields[stat.ST_UID] = os.geteuid() + 1
        return os.stat_result(fields)

    with patch.object(Path, "lstat", lstat):
        yield


def canonical_pool_marker(pool_id):
    """The bytes Go's encodePoolIdentity publishes, written out literally rather than through the reader under test."""
    return b'{"version":1,"pool_id":"%s"}' % pool_id.encode()


def write_pool_marker(pool_root, raw, mode=POOL_MARKER_MODE):
    """Replace pool_root's marker with raw bytes in a regular file of this user with mode, private by default."""
    marker = Path(pool_root) / POOL_MARKER_NAME
    marker.unlink(missing_ok=True)
    marker.write_bytes(raw)
    marker.chmod(mode)
    return marker
