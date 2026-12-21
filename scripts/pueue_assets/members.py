"""Accept the exact flat tar inventory and copy only selected members."""

from __future__ import annotations

import os
import tarfile
from typing import IO

from scripts.pueue_assets import distribution
from scripts.pueue_assets.distribution import InstallError


def validate_members(container: IO[bytes]) -> dict[str, tarfile.TarInfo]:
    selected: dict[str, tarfile.TarInfo] = {}
    seen: set[str] = set()
    length = container.seek(0, os.SEEK_END)
    container.seek(0)
    while True:
        header = container.read(tarfile.BLOCKSIZE)
        if len(header) != tarfile.BLOCKSIZE:
            raise InstallError("truncated distribution tar header")
        if header == bytes(tarfile.BLOCKSIZE):
            # Require the tar end marker and reject appended/concatenated entries.
            tail = container.read(tarfile.BLOCKSIZE)
            if tail != bytes(tarfile.BLOCKSIZE):
                raise InstallError("invalid distribution tar end marker")
            while chunk := container.read(distribution.CHUNK):
                if any(chunk):
                    raise InstallError("unexpected trailing distribution tar data")
            break
        member = tarfile.TarInfo.frombuf(header, "utf-8", "strict")
        if member.name not in distribution.MEMBERS or member.name in seen or len(seen) >= len(distribution.MEMBERS):
            raise InstallError(f"unexpected or duplicate archive member: {member.name!r}")
        seen.add(member.name)
        limit = distribution.MAX_SELECTED if member.name in distribution.PAIR else distribution.MAX_OTHER
        if member.type not in {tarfile.REGTYPE, tarfile.AREGTYPE} or member.linkname:
            raise InstallError(f"archive member must be a plain regular file: {member.name}")
        if not 0 < member.size <= limit or not member.mode & 0o111 or member.mode & 0o7000:
            raise InstallError(f"invalid size or executable mode for archive member: {member.name}")
        member.offset_data = container.tell()
        following = member.offset_data + ((member.size + 511) // 512) * 512
        if following > length:
            raise InstallError(f"truncated archive member: {member.name}")
        if member.name in distribution.PAIR:
            selected[member.name] = member
        container.seek(following)
    if seen != distribution.MEMBERS:
        raise InstallError("archive is missing required distribution members")
    return selected


def copy_member(container: IO[bytes], target: IO[bytes], member: tarfile.TarInfo) -> None:
    container.seek(member.offset_data)
    remaining = member.size
    while remaining:
        chunk = container.read(min(distribution.CHUNK, remaining))
        if not chunk or target.write(chunk) != len(chunk):
            raise InstallError(f"incomplete archive member read/write: {member.name}")
        remaining -= len(chunk)
