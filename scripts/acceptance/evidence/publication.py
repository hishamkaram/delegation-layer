"""Publish one complete file under a pinned parent using the caller's rename policy."""

from __future__ import annotations

from collections.abc import Callable
import os
from pathlib import Path
import secrets
import tempfile
from typing import Literal

from scripts.acceptance.descriptors import closing_owned
from scripts.acceptance.directories.operations import _DIRECTORY_OPEN_FLAGS, _remove_entry_at
from scripts.acceptance.evidence.byteio import write_all


class IdentityChanged(RuntimeError):
    """A visible directory or file no longer identifies the pinned object."""


def staging_prefix(path: Path) -> str:
    return "." + Path(path).name + "."


def replace(source_fd: int, name: str, destination_fd: int, final: str) -> None:
    os.replace(name, final, src_dir_fd=source_fd, dst_dir_fd=destination_fd)


def publish(path: Path, data: bytes, *, rename: Callable[[int, str, int, str], None],
            suffix: Literal[".staging", ".tmp"], directory_error: Exception | None = None) -> None:
    """Hold both pins through publication and acknowledgment. Never roll back a rename."""
    parent = os.open(path.parent, _DIRECTORY_OPEN_FLAGS)
    syncing = False
    try:
        with closing_owned(parent):
            _require_parent(path, parent)
            name, descriptor = _create_stage(parent, path, suffix)
            with closing_owned(descriptor):
                _write_and_rename(parent, name, descriptor, path, data, rename)
                # The stage name is free for reuse even on a directory sync failure.
                syncing = True
                os.fsync(parent)
                syncing = False
                _require_parent(path, parent)
                _require_entry(_entry(parent, path.name), descriptor)
            syncing = True  # The directory close also belongs to its sync contract.
    except OSError as error:
        if syncing and directory_error is not None:
            raise directory_error from error
        raise


def _write_and_rename(parent: int, name: str, descriptor: int, path: Path, data: bytes,
                      rename: Callable[[int, str, int, str], None]) -> None:
    try:
        write_all(descriptor, data)
        os.fchmod(descriptor, 0o600)
        os.fsync(descriptor)
        _require_parent(path, parent)
        _require_stage(_entry(parent, name), descriptor)
        rename(parent, name, parent, path.name)
    except BaseException as primary:
        _discard_unpublished(parent, name, descriptor, primary)
        raise


def _create_stage(parent: int, path: Path, suffix: str) -> tuple[str, int]:
    flags = os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW | os.O_CLOEXEC
    for _ in range(tempfile.TMP_MAX):
        name = staging_prefix(path) + secrets.token_urlsafe(6) + suffix
        try:
            return name, os.open(name, flags, 0o600, dir_fd=parent)
        except FileExistsError:
            continue
    raise FileExistsError("no unused evidence staging name")


def _require_parent(path: Path, parent: int) -> None:
    if not os.path.samestat(path.parent.lstat(), os.fstat(parent)):
        raise IdentityChanged("evidence parent directory changed")


def _entry(parent: int, name: str) -> os.stat_result:
    return os.stat(name, dir_fd=parent, follow_symlinks=False)


def _require_entry(visible: os.stat_result, descriptor: int) -> os.stat_result:
    held = os.fstat(descriptor)
    if not os.path.samestat(visible, held):
        raise IdentityChanged("evidence file identity changed")
    return held


def _require_stage(visible: os.stat_result, descriptor: int) -> os.stat_result:
    held = _require_entry(visible, descriptor)
    # An interrupted rename may have committed and the name may already have
    # been reused for a hard link to the published file.
    if held.st_nlink != 1:
        raise IdentityChanged("evidence staging name is not exclusive")
    return held


def _discard_unpublished(parent: int, name: str, descriptor: int, primary: BaseException) -> None:
    try:
        try:
            visible = _entry(parent, name)
        except FileNotFoundError:
            # A rename can commit and still raise. Never remove its destination.
            return
        held = _require_stage(visible, descriptor)
        _remove_entry_at(parent, name, (held.st_dev, held.st_ino))
    except BaseException as cleanup:
        primary.add_note(f"evidence staging cleanup failed: {cleanup}")
        for note in getattr(cleanup, "__notes__", ()):
            primary.add_note(note)
