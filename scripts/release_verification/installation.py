"""Represent the installation resolver selection as exact paths, never file hashes."""

from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path

from scripts.acceptance.evidence.source import VerificationError


MAX_BINARY = 128 * 1024 * 1024


BINARIES = ("delegate", "delegate-run", "pueue", "pueued")




@dataclass(frozen=True)
class InstalledExecutables:
    """The installation resolver's four selected paths, never executable byte identities."""

    delegate: Path
    delegate_run: Path
    pueue: Path
    pueued: Path

    def __post_init__(self) -> None:
        if not all(isinstance(path, Path) and path.is_absolute()
                   and not any(char in str(path) for char in "\t\r\n\0")
                   and ".." not in path.parts for path in self.as_mapping().values()):
            raise VerificationError("installed_executables_invalid", "validate-binaries")

    def as_mapping(self) -> dict[str, Path]:
        return dict(zip(BINARIES, (self.delegate, self.delegate_run, self.pueue, self.pueued)))

    def to_record(self) -> dict[str, object]:
        return {"schema_version": 1, "representation": "installed-paths",
                "paths": {name: str(path) for name, path in self.as_mapping().items()}}


def installed_executables(paths: dict[str, Path]) -> InstalledExecutables:
    if set(paths) != set(BINARIES):
        raise VerificationError("installed_executables_invalid", "validate-binaries")
    return InstalledExecutables(*(paths[name] for name in BINARIES))
