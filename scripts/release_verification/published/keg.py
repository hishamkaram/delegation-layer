"""Resolve regular executables in the selected keg."""

from __future__ import annotations

from pathlib import Path
import os
import stat

from scripts.release_verification.installation import BINARIES
from scripts.release_verification.installation import MAX_BINARY
from scripts.acceptance.evidence.source import VerificationError


_LIBEXEC = frozenset({"pueue", "pueued"})


def keg_binaries(keg: Path) -> dict[str, Path]:
    """The four regular executables of the resolved keg: bin/ for delegate, libexec/ for pueue."""
    paths = {}
    try:
        keg = keg.resolve(strict=True)
        for name in BINARIES:
            path = keg / ("libexec" if name in _LIBEXEC else "bin") / name
            info = path.lstat()
            if (not stat.S_ISREG(info.st_mode) or not os.access(path, os.X_OK)
                    or path.resolve(strict=True).parent != path.parent or info.st_size > MAX_BINARY):
                raise VerificationError("homebrew_binary_invalid", "inspect-binaries")
            paths[name] = path
    except OSError:
        raise VerificationError("homebrew_binary_invalid", "inspect-binaries") from None
    return paths
