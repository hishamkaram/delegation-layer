"""Inspect the installed paths and versions of the selected release binaries."""

from __future__ import annotations

from collections.abc import Mapping
from pathlib import Path
import re
from typing import Protocol
import os
import stat

from scripts.release_verification.installation import BINARIES
from scripts.release_verification.installation import MAX_BINARY
from scripts.acceptance.evidence.source import VerificationError


def binary_version(output: bytes, name: str) -> str:
    try:
        line = output.decode("utf-8").splitlines()[0].strip()
        value = line[len(name) + 1:].split(maxsplit=1)[0] if line.startswith(name + " ") else ""
    except (UnicodeError, IndexError):
        value = ""
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9.+_-]{0,63}", value):
        raise VerificationError("version_output_invalid", f"version-{name}")
    return value


def inspect_binaries(directory: Path, receipt: dict) -> dict[str, Path]:
    paths = {}
    for name in BINARIES:
        path = directory / name
        try:
            info = path.lstat()
        except OSError:
            raise VerificationError("release_binary_missing", "inspect-binaries") from None
        resolved = path.resolve(strict=True)
        if (not stat.S_ISREG(info.st_mode) or not os.access(path, os.X_OK)
                or resolved.parent != directory.resolve() or info.st_size > MAX_BINARY):
            raise VerificationError("release_binary_invalid", "inspect-binaries")
        receipt["binaries"][name] = {
            "path": str(resolved),
        }
        paths[name] = resolved
    return paths


class IdentityRun(Protocol):
    """One bounded child in the caller's fixed environment and working directory."""

    def __call__(self, name: str, argv: list[str], *, capture: bool = False) -> bytes: ...


def exercise_binary_identity(*, run: IdentityRun, executables: Mapping[str, str],
                             package_version: str, receipt: dict) -> str:
    """Record and check the delegate version, record supervisor versions, run the catalogs.

    ``executables`` maps delegate, pueue and pueued to a command name or verified absolute path.
    """
    delegate = executables["delegate"]
    actual = binary_version(run("delegate-version", [delegate, "version"], capture=True), "delegate")
    receipt["delegate_build_identity"] = {"version": actual}
    if actual != package_version:
        raise VerificationError("delegate_version_mismatch", "verify-delegate-version")
    for name in ("pueue", "pueued"):
        receipt["binaries"][name]["version"] = binary_version(
            run(f"{name}-version", [executables[name], "--version"], capture=True), name)
    run("delegate-providers", [delegate, "providers", "--json"])
    run("delegate-capabilities", [delegate, "capabilities", "--provider", "pi:json", "--json"])
    return actual
