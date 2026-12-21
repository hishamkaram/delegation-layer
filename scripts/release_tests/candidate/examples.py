"""Finite candidate manifests and hosted locator examples."""

from __future__ import annotations

from scripts.acceptance.evidence.digests import sha
from scripts.release_verification.candidate.manifest import ArtifactEntry
from scripts.release_verification.candidate.manifest import BuildInputs
from scripts.release_verification.candidate.locator import CandidateLocator
from scripts.release_verification.candidate.manifest import CandidateManifest
from scripts.release_verification.candidate.manifest import SourceIdentity
from scripts.release_verification.candidate.manifest import Toolchains
from scripts.release_verification.candidate.encoding import encode_manifest
from scripts.release_verification.candidate.inventory import expected_inventory


VERSION = "0.1.37"


COMMIT = "a" * 40


TREE = "b" * 40


BASE = "c" * 40


REPOSITORY = "hishamkaram/delegation-layer"


def manifest(version: str = VERSION) -> CandidateManifest:
    artifacts = tuple(
        ArtifactEntry(path=path, kind=kind, os=os_name, arch=arch, size=1000 + index,
                      sha256=sha(path.encode()))
        for index, (path, kind, os_name, arch) in enumerate(expected_inventory(version)))
    return CandidateManifest(
        version=version, build_tag="v" + version,
        source=SourceIdentity(commit=COMMIT, tree=TREE, base_commit=BASE),
        build=BuildInputs(goreleaser_config_sha256="1" * 64,
                          go_sum_sha256="2" * 64,
                          toolchains=Toolchains(go="1.27.3", goreleaser="2.18.1",
                                                python="3.12.13", node="22.11.0")),
        artifacts=artifacts,
    )


def locator_for(value: CandidateManifest) -> CandidateLocator:
    return CandidateLocator(repository=REPOSITORY, run_id=901, run_attempt=1,
                            artifact_id=77, artifact_archive_sha256="f" * 64,
                            manifest_sha256=sha(encode_manifest(value)))
