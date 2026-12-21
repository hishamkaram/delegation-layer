"""Validated source, build inputs and distribution manifest."""

from __future__ import annotations

from dataclasses import dataclass
import posixpath

from scripts.release_verification.candidate.codec import HEX_SHA256
from scripts.release_verification.candidate.codec import VERSION_RE
from scripts.acceptance.evidence.source import revision
from scripts.release_verification.candidate.codec import sha256_hex
from scripts.acceptance.evidence.source import text
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.candidate.inventory import ArtifactKind, entry_limit, expected_inventory


STAGE = "validate-candidate-manifest"


def _safe_relative_path(value: object) -> bool:
    return (isinstance(value, str) and 0 < len(value) <= 255 and value.isascii()
            and value.isprintable() and not value.startswith("/") and "\\" not in value
            and posixpath.normpath(value) == value and ".." not in value.split("/"))


@dataclass(frozen=True)
class ArtifactEntry:
    path: str
    kind: ArtifactKind
    os: str | None
    arch: str | None
    size: int
    sha256: str

    def __post_init__(self) -> None:
        if not _safe_relative_path(self.path):
            raise VerificationError("candidate_artifact_path_invalid", STAGE)
        if (not isinstance(self.kind, ArtifactKind) or isinstance(self.size, bool)
                or not isinstance(self.size, int)
                or not isinstance(self.sha256, str) or HEX_SHA256.fullmatch(self.sha256) is None):
            raise VerificationError("candidate_artifact_invalid", STAGE)
        if not 0 < self.size <= entry_limit(self.kind):
            raise VerificationError("candidate_artifact_invalid", STAGE)


@dataclass(frozen=True)
class SourceIdentity:
    """The commit actually built, its tree, and the PR base it was built against."""

    commit: str
    tree: str
    base_commit: str

    def __post_init__(self) -> None:
        for value in (self.commit, self.tree, self.base_commit):
            revision(value, STAGE)


@dataclass(frozen=True)
class Toolchains:
    go: str
    goreleaser: str
    python: str
    node: str

    def __post_init__(self) -> None:
        for value in (self.go, self.goreleaser, self.python, self.node):
            text(value, VERSION_RE, STAGE)


@dataclass(frozen=True)
class BuildInputs:
    """Toolchain, configuration and dependency identity of the build."""

    goreleaser_config_sha256: str
    go_sum_sha256: str
    toolchains: Toolchains

    def __post_init__(self) -> None:
        sha256_hex(self.goreleaser_config_sha256, STAGE)
        sha256_hex(self.go_sum_sha256, STAGE)


@dataclass(frozen=True)
class CandidateManifest:
    version: str
    build_tag: str
    source: SourceIdentity
    build: BuildInputs
    artifacts: tuple[ArtifactEntry, ...]

    def __post_init__(self) -> None:
        text(self.version, VERSION_RE, STAGE)
        if self.build_tag != "v" + self.version:
            raise VerificationError("candidate_build_tag_mismatch", STAGE)
        paths = [entry.path for entry in self.artifacts]
        if len(set(paths)) != len(paths):
            raise VerificationError("candidate_artifact_duplicate", STAGE)
        observed = tuple((entry.path, entry.kind, entry.os, entry.arch) for entry in self.artifacts)
        if observed != expected_inventory(self.version):
            raise VerificationError("candidate_artifact_inventory_mismatch", STAGE)

    def archive(self, os_name: str, arch: str) -> ArtifactEntry:
        for entry in self.artifacts:
            if entry.kind is ArtifactKind.ARCHIVE and (entry.os, entry.arch) == (os_name, arch):
                return entry
        raise VerificationError("candidate_platform_unknown", STAGE)
