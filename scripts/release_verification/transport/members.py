"""Read precisely the listed plain ZIP members with per-member byte bounds and CRC."""

from __future__ import annotations

from collections.abc import Mapping
import io
import stat
import zipfile
import zlib

from scripts.release_verification.transport.refusal import _refuse


ZIP_INVALID = "artifact_zip_invalid"
ZIP_INVENTORY_MISMATCH = "artifact_zip_inventory_mismatch"
ZIP_MEMBER_INVALID = "artifact_zip_member_invalid"
ZIP_MEMBER_TOO_LARGE = "artifact_zip_member_too_large"
_READ_CHUNK = 64 * 1024
_ENCRYPTION_FLAGS = 0x01 | 0x40
_SUPPORTED_COMPRESSION = frozenset({zipfile.ZIP_STORED, zipfile.ZIP_DEFLATED})
_ZIP_ERRORS = (zipfile.BadZipFile, zlib.error, EOFError, OSError, UnicodeDecodeError, NotImplementedError)


def read_exact_zip(data: bytes, limits: Mapping[str, int]) -> dict[str, bytes]:
    """Exactly the members ``limits`` names, each read through EOF within its own bound."""
    try:
        bundle = zipfile.ZipFile(io.BytesIO(data))
    except _ZIP_ERRORS as error:
        raise _refuse(ZIP_INVALID) from error
    with bundle:
        infos = bundle.infolist()
        if len(infos) != len(limits) or {info.filename for info in infos} != set(limits):
            raise _refuse(ZIP_INVENTORY_MISMATCH)
        return {info.filename: _read_member(bundle, info, limits[info.filename]) for info in infos}


def _read_member(bundle: zipfile.ZipFile, info: zipfile.ZipInfo, limit: int) -> bytes:
    file_type = stat.S_IFMT(info.external_attr >> 16)
    if (info.filename != info.orig_filename or info.is_dir() or file_type not in (0, stat.S_IFREG)
            or info.flag_bits & _ENCRYPTION_FLAGS or info.compress_type not in _SUPPORTED_COMPRESSION):
        raise _refuse(ZIP_MEMBER_INVALID)
    if info.file_size > limit:
        raise _refuse(ZIP_MEMBER_TOO_LARGE)
    data = bytearray()
    try:
        with bundle.open(info) as member:
            while chunk := member.read(_READ_CHUNK):
                data += chunk
                if len(data) > limit:
                    raise _refuse(ZIP_MEMBER_TOO_LARGE)
    except _ZIP_ERRORS as error:
        raise _refuse(ZIP_INVALID) from error
    if len(data) != info.file_size:
        raise _refuse(ZIP_INVALID)
    return bytes(data)
