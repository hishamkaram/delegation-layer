"""Create owner-only files with complete writes and exactly one descriptor close."""

from __future__ import annotations

from pathlib import Path
import errno
import os

from scripts.acceptance.evidence.byteio import write_all
from scripts.acceptance.evidence.source import _reject_parent_components, _reject_symlink_components
from scripts.acceptance.evidence.source import VerificationError


def create_new_file(path: Path, code: str, *, stage: str) -> int:
    """Create one owner-only regular file and return its open descriptor; the caller closes it.

    Links and existing paths are never reused. A path-guard refusal reports the
    ``validate-paths`` stage; a failure to create the leaf reports the caller's ``stage``.
    """
    _reject_parent_components(path, code)
    _reject_symlink_components(path, code)
    try:
        return os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | getattr(os, "O_NOFOLLOW", 0),
                       0o600)
    except OSError:
        raise VerificationError(code, stage) from None


def write_new_file(path: Path, data: bytes, *, path_code: str, write_code: str, stage: str) -> None:
    """Create ``path`` owner-only, write and sync exactly ``data``, and close it exactly once.

    A path refusal is ``create_new_file``'s. A write or sync ``OSError`` becomes
    ``write_code``. Any primary exception, including an interrupt, closes the
    descriptor once and is re-raised as the same object; a close failure on that
    path only adds the errno note ``file close failed: <ERRNO>``. A close-only
    failure becomes ``write_code``. Nothing is retried or removed: the file stays
    with the caller on every outcome.
    """
    descriptor = create_new_file(path, path_code, stage=stage)
    try:
        try:
            write_all(descriptor, data)
            os.fsync(descriptor)
        except OSError:
            raise VerificationError(write_code, stage) from None
    except BaseException as primary:
        try:
            os.close(descriptor)
        except OSError as close_error:
            primary.add_note("file close failed: " + errno.errorcode.get(close_error.errno or 0, "unknown"))
        raise
    try:
        os.close(descriptor)
    except OSError:
        raise VerificationError(write_code, stage) from None
