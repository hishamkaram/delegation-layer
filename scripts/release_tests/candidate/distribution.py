"""Finite inventory files and their exact manifest bytes."""

from __future__ import annotations

from scripts.acceptance.evidence.digests import sha
from scripts.release_verification.candidate_build.plan import BuildRequest
from scripts.release_verification.candidate_build.plan import build_inputs
from scripts.release_verification.candidate_build.plan import build_manifest
from scripts.release_verification.candidate.inventory import ArtifactKind
from scripts.release_verification.candidate.encoding import encode_manifest
from scripts.release_verification.candidate.inventory import expected_inventory
from scripts.release_tests.candidate.identity import VERSION, COMMIT, BASE, TREE, REPOSITORY


ARCHIVE_PATHS = tuple(path for path, kind, _os, _arch in expected_inventory(VERSION)
                      if kind is ArtifactKind.ARCHIVE)


def payload_files(**overrides: bytes) -> dict[str, bytes]:
    """Small distinct bytes for each of the seven inventory files, with overrides."""
    files = {path: f"{path} fixture bytes\n".encode() for path, *_ in expected_inventory(VERSION)}
    files.update(overrides)
    return files


def manifest_bytes(files: dict[str, bytes], *, commit: str = COMMIT) -> bytes:
    """The canonical producer's manifest of exactly these files."""
    request = BuildRequest(version=VERSION, commit=commit, base_commit=BASE, repository=REPOSITORY)
    inputs = build_inputs(config_sha256="1" * 64,
                          go_sum_sha256="2" * 64, go="1.27.3", goreleaser="2.18.1",
                          python="3.12.13", node="22.11.0")
    observed = {path: (len(data), sha(data)) for path, data in files.items()}
    return encode_manifest(build_manifest(request, tree=TREE, inputs=inputs, files=observed))
