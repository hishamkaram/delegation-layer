"""Bound every archive transfer and refuse short writes."""

from __future__ import annotations

import gzip
from typing import IO

from scripts.pueue_assets import distribution
from scripts.pueue_assets.distribution import InstallError


def copy_bounded(source: IO[bytes] | gzip.GzipFile, target: IO[bytes], limit: int) -> int:
    total = 0
    while chunk := source.read(min(distribution.CHUNK, limit - total + 1)):
        total += len(chunk)
        if total > limit:
            raise InstallError(f"archive stream exceeds its {limit}-byte bound")
        written = target.write(chunk)
        if written != len(chunk):
            raise InstallError("archive staging write made incomplete progress")
    return total
