"""Bounded verification and extraction of a candidate ZIP payload."""

from __future__ import annotations

import errno
import hashlib
import os
from pathlib import Path
import stat
from typing import BinaryIO, IO
import zipfile
import zlib

from scripts.release_verification.candidate.inventory import MANIFEST_PATH
from scripts.release_verification.candidate.encoding import MAX_MANIFEST_BYTES
from scripts.release_verification.candidate.inventory import PAYLOAD_MEMBER_COUNT
from scripts.release_verification.candidate.manifest import CandidateManifest
from scripts.release_verification.candidate.encoding import parse_manifest
from scripts.release_verification.candidate.inventory import payload_paths
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.filesystem import create_new_file
from scripts.acceptance.evidence.byteio import write_all
from scripts.release_verification.candidate.observations import STAGE


# The largest single read of the container. It covers the largest spec-valid read
# for this payload (PAYLOAD_MEMBER_COUNT central entries of 46 + 3 * 65,535 bytes),
# the end-of-archive tail, one local header field, and one member chunk. It bounds
# each allocation, not total memory.
_MAX_ZIP_READ_BYTES = 2 * 1024 * 1024


_MEMBER_CHUNK = 1024 * 1024


# General-purpose flag bits 0 (encrypted) and 6 (strong encryption).
_ENCRYPTION_FLAGS = 0x01 | 0x40


_SUPPORTED_COMPRESSION = frozenset({zipfile.ZIP_STORED, zipfile.ZIP_DEFLATED})


# What a malformed container raises from the standard reader; never VerificationError.
# A UTF-8-flagged name that is not UTF-8 raises UnicodeDecodeError; an extract version
# above the reader's, or central flag bit 5 (patched data), raises NotImplementedError.
_ZIP_ERRORS = (zipfile.BadZipFile, zlib.error, EOFError, OSError, UnicodeDecodeError, NotImplementedError)


class _BoundedZipInput:
    """The container as ZipFile reads it, refusing any single read over the budget.

    A request is resolved against the bytes that remain, so an unbounded or
    oversized request that would return the same bytes is forwarded as exactly
    that size, and the refusal happens before anything is read. The caller keeps
    the file immutable and exclusive for the whole load and closes it.
    """

    def __init__(self, raw: BinaryIO):
        self._raw = raw

    def read(self, size: int | None = -1) -> bytes:
        remaining = max(os.fstat(self._raw.fileno()).st_size - self._raw.tell(), 0)
        effective = remaining if size is None or size < 0 else min(size, remaining)
        if effective > _MAX_ZIP_READ_BYTES:
            raise VerificationError("candidate_zip_read_budget_exceeded", STAGE)
        return self._raw.read(effective)

    def seek(self, offset: int, whence: int = os.SEEK_SET) -> int:
        return self._raw.seek(offset, whence)

    def tell(self) -> int:
        return self._raw.tell()

    def seekable(self) -> bool:
        return self._raw.seekable()


def _verify_payload(raw: BinaryIO, *, head_sha: str,
                    payload: Path) -> tuple[CandidateManifest, str]:
    """Check every member before any write, then stream each one into a new payload file."""
    try:
        bundle = zipfile.ZipFile(_BoundedZipInput(raw))
    except _ZIP_ERRORS as error:
        raise VerificationError("candidate_zip_invalid", STAGE) from error
    with bundle:
        members = _flat_members(bundle.infolist())
        if MANIFEST_PATH not in members:
            raise VerificationError("candidate_zip_inventory_mismatch", STAGE)
        manifest_info = members[MANIFEST_PATH]
        manifest_bytes = _read_manifest(bundle, manifest_info)
        manifest = parse_manifest(manifest_bytes)
        manifest_digest = hashlib.sha256(manifest_bytes).hexdigest()
        if manifest.source.commit != head_sha:
            raise VerificationError("candidate_source_mismatch", STAGE)
        if tuple(sorted(members)) != payload_paths(manifest.version):
            raise VerificationError("candidate_zip_inventory_mismatch", STAGE)
        _copy_member(bundle, manifest_info, payload / MANIFEST_PATH,
                     size=manifest_info.file_size, sha256=manifest_digest)
        for entry in manifest.artifacts:
            _copy_member(bundle, members[entry.path], payload / entry.path, size=entry.size,
                         sha256=entry.sha256)
    return manifest, manifest_digest


def _flat_members(infos: list[zipfile.ZipInfo]) -> dict[str, zipfile.ZipInfo]:
    if len(infos) != PAYLOAD_MEMBER_COUNT:
        raise VerificationError("candidate_zip_inventory_mismatch", STAGE)
    members: dict[str, zipfile.ZipInfo] = {}
    for info in infos:
        if not _plain_member(info) or info.filename in members:
            raise VerificationError("candidate_zip_member_invalid", STAGE)
        members[info.filename] = info
    return members


def _plain_member(info: zipfile.ZipInfo) -> bool:
    """An unencrypted STORED or DEFLATED regular file with an unchanged flat name."""
    name = info.filename
    file_type = stat.S_IFMT(info.external_attr >> 16)
    return (name == info.orig_filename and name not in {"", ".", ".."} and name.isascii()
            and name.isprintable() and "/" not in name and "\\" not in name and not info.is_dir()
            and file_type in (0, stat.S_IFREG) and not info.flag_bits & _ENCRYPTION_FLAGS
            and info.compress_type in _SUPPORTED_COMPRESSION)


def _open_member(bundle: zipfile.ZipFile, info: zipfile.ZipInfo) -> IO[bytes]:
    try:
        return bundle.open(info)
    except _ZIP_ERRORS as error:
        raise VerificationError("candidate_zip_invalid", STAGE) from error


def _read_chunk(member: IO[bytes]) -> bytes:
    """Read at most one chunk; the standard reader checks the CRC when the member ends."""
    try:
        return member.read(_MEMBER_CHUNK)
    except _ZIP_ERRORS as error:
        raise VerificationError("candidate_zip_invalid", STAGE) from error


def _read_manifest(bundle: zipfile.ZipFile, info: zipfile.ZipInfo) -> bytes:
    if info.file_size > MAX_MANIFEST_BYTES:
        raise VerificationError("candidate_manifest_too_large", STAGE)
    data = bytearray()
    with _open_member(bundle, info) as member:
        while chunk := _read_chunk(member):
            data += chunk
            if len(data) > MAX_MANIFEST_BYTES:
                raise VerificationError("candidate_manifest_too_large", STAGE)
    return bytes(data)


def _copy_member(bundle: zipfile.ZipFile, info: zipfile.ZipInfo, destination: Path, *, size: int,
                 sha256: str) -> None:
    """Stream one member into a new file, never writing past ``size``; keep it on failure."""
    if info.file_size != size:
        raise VerificationError("candidate_payload_member_mismatch", STAGE)
    descriptor = create_new_file(destination, "candidate_payload_path_invalid", stage=STAGE)
    digest, written, failure = hashlib.sha256(), 0, None
    try:
        with _open_member(bundle, info) as member:
            while chunk := _read_chunk(member):
                written += len(chunk)
                if written > size:
                    raise VerificationError("candidate_payload_member_mismatch", STAGE)
                _write_payload(descriptor, chunk)
                digest.update(chunk)
        _sync(descriptor)
    except BaseException as error:
        failure = error
        raise
    finally:
        _close_payload_file(descriptor, failure)
    if written != size or digest.hexdigest() != sha256:
        raise VerificationError("candidate_payload_member_mismatch", STAGE)


def _write_payload(descriptor: int, data: bytes) -> None:
    try:
        write_all(descriptor, data)
    except OSError as error:
        raise VerificationError("candidate_payload_write_failed", STAGE) from error


def _sync(descriptor: int) -> None:
    try:
        os.fsync(descriptor)
    except OSError as error:
        raise VerificationError("candidate_payload_write_failed", STAGE) from error


def _close_payload_file(descriptor: int, failure: BaseException | None) -> None:
    """Close one payload file; a close fault never replaces a primary failure."""
    try:
        os.close(descriptor)
    except OSError as close_error:
        if failure is None:
            raise VerificationError("candidate_payload_close_failed", STAGE) from close_error
        failure.add_note("payload file close failed: " + errno.errorcode.get(
            close_error.errno or 0, "unknown"))
