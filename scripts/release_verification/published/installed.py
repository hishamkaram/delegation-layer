"""Observe installed skill files, treating executable roles as metadata only."""

from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path
import hashlib
import stat

from scripts.acceptance.evidence.source import MAX_SOURCE_FILE
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.inventory import _bounded_children
from scripts.acceptance.evidence.source import _bounded_file_bytes
from scripts.release_verification.published.skill import MAX_SKILL_FILES
from scripts.release_verification.published.skill import safe_skill_path


_MAX_TREE_DEPTH = 8


def _skill_executable_role(path: str) -> bool:
    # Skill scripts are installed executable roles, even when invoked through a
    # shell with mode 0644; the current callback is scripts/delegate-routing-context.sh.
    return path.startswith("scripts/")


@dataclass(frozen=True)
class SkillExecutableMetadata:
    path: str
    size: int
    mode: int


@dataclass(frozen=True)
class InstalledSkillObservation:
    files: tuple[str, ...]
    data_digests: tuple[tuple[str, str], ...]
    executables: tuple[SkillExecutableMetadata, ...]


def observe_installed_skill(root: Path) -> InstalledSkillObservation:
    """Observe exact regular-file inventory; hash data, never installed callbacks."""
    digests: dict[str, str] = {}
    files: list[str] = []
    executables: list[SkillExecutableMetadata] = []
    pending = [(root, "", 0)]
    while pending:
        directory, prefix, depth = pending.pop()
        if depth > _MAX_TREE_DEPTH:
            raise VerificationError("installed_skill_invalid", "verify-skill")
        for child in _bounded_children(directory):
            relative = f"{prefix}{child.name}"
            try:
                metadata = child.lstat()
            except OSError:
                raise VerificationError("installed_skill_invalid", "verify-skill") from None
            if stat.S_ISDIR(metadata.st_mode):
                pending.append((child, relative + "/", depth + 1))
            elif stat.S_ISREG(metadata.st_mode):
                relative = safe_skill_path(relative)
                if metadata.st_size > MAX_SOURCE_FILE:
                    raise VerificationError("installed_skill_invalid", "verify-skill")
                files.append(relative)
                if _skill_executable_role(relative):
                    executables.append(SkillExecutableMetadata(relative, metadata.st_size, stat.S_IMODE(metadata.st_mode)))
                elif metadata.st_mode & 0o111:
                    # New executable roles need explicit classification before any byte read.
                    raise VerificationError("installed_skill_executable_unknown", "verify-skill")
                else:
                    digests[relative] = hashlib.sha256(
                        _bounded_file_bytes(child, MAX_SOURCE_FILE, "installed_skill_invalid")).hexdigest()
            else:
                raise VerificationError("installed_skill_invalid", "verify-skill")
            if len(files) > MAX_SKILL_FILES:
                raise VerificationError("installed_skill_invalid", "verify-skill")
    return InstalledSkillObservation(tuple(sorted(files)), tuple(sorted(digests.items())),
                                     tuple(sorted(executables, key=lambda entry: entry.path)))


def require_installed_skill(expected: dict[str, str], observed: InstalledSkillObservation,
                            code: str, stage: str) -> None:
    """Compare inventory and data integrity separately from executable metadata."""
    expected_data = {path: digest for path, digest in expected.items() if not _skill_executable_role(path)}
    if set(observed.files) != set(expected) or dict(observed.data_digests) != expected_data:
        raise VerificationError(code, stage)
