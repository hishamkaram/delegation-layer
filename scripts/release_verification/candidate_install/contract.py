"""Candidate install request identity, paths and repository validation."""

from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path
import re

from scripts.release_verification.contract import TAG_RE
from scripts.acceptance.evidence.source import VerificationError


_REPOSITORY_RE = re.compile(r"[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+")


@dataclass(frozen=True)
class CandidateFiles:
    """The caller-validated local files that stand in for the future release assets.

    Each channel supplies only the files it consumes: Homebrew reads the
    archive through its formula and never fetches the checksums.
    """

    archive: Path
    checksums: Path | None = None
    package: Path | None = None
    formula: Path | None = None

    def roles(self) -> tuple[tuple[str, Path], ...]:
        roles = (("archive", self.archive), ("checksums", self.checksums), ("package", self.package),
                 ("formula", self.formula))
        return tuple((role, path) for role, path in roles if path is not None)


@dataclass(frozen=True)
class CandidateInstallRequest:
    """One verified candidate distribution and its expected skill files."""

    tag: str
    repo: str
    installer: Path
    files: CandidateFiles
    skill: tuple[tuple[str, str], ...]

    def skill_digests(self) -> dict[str, str]:
        return dict(self.skill)

    def package_version(self) -> str:
        match = TAG_RE.fullmatch(self.tag)
        if match is None:
            raise VerificationError("invalid_release_tag", "validate-tag")
        return match.group(1)


def require_repository(repo: object, stage: str) -> str:
    """Return a GitHub owner/name; a release URL never selects the repository."""
    if not isinstance(repo, str) or _REPOSITORY_RE.fullmatch(repo) is None:
        raise VerificationError("repository_invalid", stage)
    return repo


def validate_request(request: CandidateInstallRequest) -> None:
    """Shape checks only; the caller validates the distribution payload."""
    request.package_version()
    require_repository(request.repo, "validate-repository")
    for path in (request.installer, *(path for _, path in request.files.roles())):
        if not path.is_absolute() or any(char in str(path) for char in "\t\r\n\0"):
            raise VerificationError("candidate_path_invalid", "validate-candidate")


STAGE = "candidate-install"
