"""Prepare exact private formula and cache files without replacing foreign bytes."""

from __future__ import annotations

from pathlib import Path
import os
import shutil
import stat

from scripts.release_verification.candidate.inventory import ArtifactKind
from scripts.release_verification.candidate.inventory import entry_limit
from scripts.acceptance.evidence.source import VerificationError
from scripts.acceptance.evidence.source import _reject_parent_components
from scripts.acceptance.evidence.source import _reject_symlink_components
from scripts.release_verification.fingerprint import bounded_digest
from scripts.release_verification.filesystem import create_new_file
from scripts.release_verification.published.prefixes import HOMEBREW_FORMULA
from scripts.release_verification.candidate_install.capabilities import STAGE


def _digest(path: Path, kind: ArtifactKind, code: str) -> str:
    return bounded_digest(path, entry_limit(kind), code)


def _real_directory(path: Path, code: str) -> Path:
    """An absolute directory reached through no symbolic link."""
    if not path.is_absolute():
        raise VerificationError(code, STAGE)
    _reject_parent_components(path, code)
    _reject_symlink_components(path, code)
    try:
        if not stat.S_ISDIR(path.lstat().st_mode):
            raise VerificationError(code, STAGE)
    except OSError:
        raise VerificationError(code, STAGE) from None
    return path


def _copy_exact(source: Path, destination: Path, digest: str, kind: ArtifactKind, code: str) -> None:
    """Stream ``source`` into a new file; the written bytes must hash to ``digest``."""
    descriptor = create_new_file(destination, code, stage=STAGE)
    with os.fdopen(descriptor, "wb") as output, source.open("rb") as data:
        shutil.copyfileobj(data, output, 1024 * 1024)
        output.flush()
        os.fsync(output.fileno())
    if _digest(destination, kind, code) != digest:
        raise VerificationError(code, STAGE)


def _place_formula(tap: Path, formula: Path, digest: str) -> Path:
    """Add the exact candidate formula bytes as a new file in the new tap's Formula directory."""
    directory = tap / "Formula"
    if not os.path.lexists(directory):
        directory.mkdir(mode=0o755)
    target = _real_directory(directory, "homebrew_tap_invalid") / f"{HOMEBREW_FORMULA}.rb"
    _copy_exact(formula, target, digest, ArtifactKind.HOMEBREW_FORMULA, "homebrew_tap_formula_conflict")
    return target


def _cache_target(cache: Path, reported: str) -> Path:
    """Brew's reported source cache file, refused unless strictly inside the owned cache.

    Parent and symbolic-link components are refused before any directory is created.
    """
    target = Path(reported)
    if not target.is_absolute():
        raise VerificationError("homebrew_cache_unexpected", STAGE)
    _reject_parent_components(target, "homebrew_cache_unexpected")
    if not target.is_relative_to(cache) or target == cache:
        raise VerificationError("homebrew_cache_unexpected", STAGE)
    _reject_symlink_components(target, "homebrew_cache_unexpected")
    current = cache
    for part in target.relative_to(cache).parts[:-1]:
        current = current / part
        if not os.path.lexists(current):
            current.mkdir(mode=0o700)
        _real_directory(current, "homebrew_cache_unexpected")
    return target


def _preseed(target: Path, archive: Path, digest: str) -> str:
    """Place the archive at the cache path, or accept identical bytes; never replace others."""
    if os.path.lexists(target):
        if _digest(target, ArtifactKind.ARCHIVE, "homebrew_cache_conflict") != digest:
            raise VerificationError("homebrew_cache_conflict", STAGE)
        return "existing-matching"
    _copy_exact(archive, target, digest, ArtifactKind.ARCHIVE, "homebrew_cache_conflict")
    return "absent-seeded"
