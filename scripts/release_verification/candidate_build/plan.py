"""Build request identity and manifest assembly from observed inputs."""

from __future__ import annotations

from collections.abc import Mapping
from dataclasses import dataclass

from scripts.release_verification.candidate.codec import VERSION_RE
from scripts.acceptance.evidence.source import revision
from scripts.acceptance.evidence.source import text
from scripts.release_verification.candidate.locator import REPOSITORY_RE
from scripts.release_verification.candidate.manifest import ArtifactEntry
from scripts.release_verification.candidate.manifest import BuildInputs
from scripts.release_verification.candidate.manifest import CandidateManifest
from scripts.release_verification.candidate.manifest import SourceIdentity
from scripts.release_verification.candidate.manifest import Toolchains
from scripts.release_verification.candidate.inventory import expected_inventory
from scripts.acceptance.evidence.source import VerificationError


STAGE = "build-candidate"


@dataclass(frozen=True)
class BuildRequest:
    """The identity a caller asks to build; the build must prove each field."""

    version: str
    commit: str
    base_commit: str
    repository: str

    def __post_init__(self) -> None:
        text(self.version, VERSION_RE, STAGE)
        revision(self.commit, STAGE)
        revision(self.base_commit, STAGE)
        text(self.repository, REPOSITORY_RE, STAGE)

    @property
    def tag(self) -> str:
        return "v" + self.version


def build_manifest(request: BuildRequest, *, tree: str, inputs: BuildInputs,
                   files: Mapping[str, tuple[int, str]]) -> CandidateManifest:
    """Bind observed (size, sha256) per inventory path to the requested identity."""
    inventory = expected_inventory(request.version)
    if set(files) != {path for path, _kind, _os, _arch in inventory}:
        raise VerificationError("candidate_files_mismatch", STAGE)
    artifacts = tuple(
        ArtifactEntry(path=path, kind=kind, os=os_name, arch=arch, size=files[path][0],
                      sha256=files[path][1])
        for path, kind, os_name, arch in inventory)
    return CandidateManifest(
        version=request.version, build_tag=request.tag,
        source=SourceIdentity(commit=request.commit, tree=tree, base_commit=request.base_commit),
        build=inputs, artifacts=artifacts)


def build_inputs(*, config_sha256: str, go_sum_sha256: str,
                 go: str, goreleaser: str, python: str, node: str) -> BuildInputs:
    return BuildInputs(
        goreleaser_config_sha256=config_sha256,
        go_sum_sha256=go_sum_sha256,
        toolchains=Toolchains(go=go, goreleaser=goreleaser, python=python, node=node))
