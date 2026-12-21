"""Bounded evidence files and durable create-once JSON publication."""

from __future__ import annotations

import hashlib
import json
from pathlib import Path

from scripts.acceptance.directories.operations import _rename_noreplace
from scripts.acceptance.directories.policy import require
from scripts.acceptance.evidence import publication
from scripts.acceptance.evidence.publication import staging_prefix


STAGING_SUFFIX = ".staging"


def is_staging_file_for(path: Path, name: str) -> bool:
    prefix = staging_prefix(path)
    if not name.startswith(prefix) or not name.endswith(STAGING_SUFFIX):
        return False
    # The directory owner reserves the prefix and suffix, not the nonce format.
    return len(name) > len(prefix) + len(STAGING_SUFFIX)


def path_present(path: Path) -> bool:
    """Return whether ``path`` names an entry, without following a final symlink.

    Only FileNotFoundError means absent, so a dangling link is present. Any
    other OSError, such as PermissionError or NotADirectoryError, propagates
    unchanged because presence is then unknown; callers own its meaning.
    """
    try:
        Path(path).lstat()
    except FileNotFoundError:
        return False
    return True


def digest(path):
    value = hashlib.sha256()
    with Path(path).open("rb") as stream:
        while block := stream.read(1024 * 1024):
            value.update(block)
    return value.hexdigest()


def write_json(path, value, replace=False):
    data = (json.dumps(value, sort_keys=True, indent=2) + "\n").encode()
    write_bytes(path, data, replace=replace)


def write_bytes(path: Path, data: bytes, *, replace: bool = False) -> None:
    """Publish complete bytes through the same durable, create-once owner as JSON."""
    rename = publication.replace if replace else _rename_noreplace
    publication.publish(Path(path), data, rename=rename, suffix=STAGING_SUFFIX)


def read_json(path, bound=1024 * 1024):
    with Path(path).open("rb") as stream:
        data = stream.read(bound + 1)
    require(len(data) <= bound, "JSON evidence exceeds bound: " + str(path))
    def pairs(entries):
        obj = {}
        for key, value in entries:
            require(key not in obj, "duplicate evidence key: " + key)
            obj[key] = value
        return obj
    return json.loads(data, object_pairs_hook=pairs)
