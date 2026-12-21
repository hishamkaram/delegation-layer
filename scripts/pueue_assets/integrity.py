"""Authenticate the complete compressed archive before any extraction."""

from __future__ import annotations

import hashlib
from typing import IO

from contextlib import AbstractContextManager
from scripts.pueue_assets import distribution
from scripts.pueue_assets.distribution import InstallError


def verify_archive(compressed: AbstractContextManager[IO[bytes]], expected: str) -> None:
    digest = hashlib.sha256()
    with compressed as archive:
        total = 0
        while chunk := archive.read(distribution.CHUNK):
            total += len(chunk)
            if total > distribution.MAX_ARCHIVE:
                raise InstallError("downloaded archive is oversized")
            digest.update(chunk)
    if total == 0 or digest.hexdigest() != expected:
        raise InstallError("downloaded distribution archive checksum mismatch")
