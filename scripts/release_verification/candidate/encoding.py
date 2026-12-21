"""Canonical manifest encoding and bounded decoding."""

from __future__ import annotations

from scripts.release_verification.candidate.codec import VERSION_RE
from scripts.release_verification.candidate.codec import encode_record
from scripts.release_verification.candidate.codec import exact_fields
from scripts.release_verification.candidate.codec import load_record
from scripts.release_verification.candidate.codec import object_list
from scripts.release_verification.candidate.codec import require_header
from scripts.acceptance.evidence.source import revision
from scripts.release_verification.candidate.codec import sha256_hex
from scripts.acceptance.evidence.source import text
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.candidate.manifest import STAGE, _safe_relative_path, ArtifactEntry, SourceIdentity, Toolchains, BuildInputs, CandidateManifest
from scripts.release_verification.candidate.inventory import ArtifactKind


MANIFEST_SCHEMA_VERSION = 2


MANIFEST_KIND = "delegation-layer-development-candidate"


MAX_MANIFEST_BYTES = 64 * 1024


# Bounds decoding; the exact inventory check owns the accepted count.
MAX_ARTIFACT_ENTRIES = 64


def _artifact_record(entry: ArtifactEntry) -> dict[str, object]:
    return {"path": entry.path, "kind": entry.kind.value, "os": entry.os, "arch": entry.arch,
            "size": entry.size, "sha256": entry.sha256}


def encode_manifest(manifest: CandidateManifest) -> bytes:
    toolchains = manifest.build.toolchains
    return encode_record({
        "schema_version": MANIFEST_SCHEMA_VERSION, "kind": MANIFEST_KIND,
        "version": manifest.version, "build_tag": manifest.build_tag,
        "source": {"commit": manifest.source.commit, "tree": manifest.source.tree,
                   "base_commit": manifest.source.base_commit},
        "build": {
            "goreleaser_config_sha256": manifest.build.goreleaser_config_sha256,
            "go_sum_sha256": manifest.build.go_sum_sha256,
            "toolchains": {"go": toolchains.go, "goreleaser": toolchains.goreleaser,
                           "python": toolchains.python, "node": toolchains.node},
        },
        "artifacts": [_artifact_record(entry) for entry in manifest.artifacts],
    }, STAGE)


def _parse_artifact(value: object) -> ArtifactEntry:
    fields = exact_fields(value, frozenset({"path", "kind", "os", "arch", "size", "sha256"}), STAGE)
    try:
        kind = ArtifactKind(fields["kind"])
    except ValueError:
        raise VerificationError("candidate_artifact_invalid", STAGE) from None
    os_name, arch = fields["os"], fields["arch"]
    if ((os_name is not None and not isinstance(os_name, str)) or
            (arch is not None and not isinstance(arch, str))):
        raise VerificationError("candidate_artifact_invalid", STAGE)
    path, size, digest = fields["path"], fields["size"], fields["sha256"]
    if not isinstance(path, str) or not _safe_relative_path(path):
        raise VerificationError("candidate_artifact_path_invalid", STAGE)
    if not isinstance(size, int) or not isinstance(digest, str):
        raise VerificationError("candidate_artifact_invalid", STAGE)
    return ArtifactEntry(path=path, kind=kind, os=os_name, arch=arch, size=size, sha256=digest)


def _parse_build(value: object) -> BuildInputs:
    fields = exact_fields(value, frozenset({
        "goreleaser_config_sha256", "go_sum_sha256",
        "toolchains"}), STAGE)
    tools = exact_fields(fields["toolchains"], frozenset({"go", "goreleaser", "python", "node"}), STAGE)
    toolchains = Toolchains(go=text(tools["go"], VERSION_RE, STAGE),
                            goreleaser=text(tools["goreleaser"], VERSION_RE, STAGE),
                            python=text(tools["python"], VERSION_RE, STAGE),
                            node=text(tools["node"], VERSION_RE, STAGE))
    return BuildInputs(
        goreleaser_config_sha256=sha256_hex(fields["goreleaser_config_sha256"], STAGE),
        go_sum_sha256=sha256_hex(fields["go_sum_sha256"], STAGE),
        toolchains=toolchains,
    )


def parse_manifest(data: bytes) -> CandidateManifest:
    value = load_record(data, max_bytes=MAX_MANIFEST_BYTES, stage=STAGE)
    require_header(value, schema_version=MANIFEST_SCHEMA_VERSION, kind=MANIFEST_KIND,
                   error="candidate_manifest_kind_invalid", stage=STAGE)
    fields = exact_fields(value, frozenset({
        "schema_version", "kind", "version", "build_tag", "source", "build", "artifacts"}), STAGE)
    source = exact_fields(fields["source"], frozenset({"commit", "tree", "base_commit"}), STAGE)
    artifacts = object_list(fields["artifacts"], max_items=MAX_ARTIFACT_ENTRIES, stage=STAGE)
    source_identity = SourceIdentity(commit=revision(source["commit"], STAGE),
                                     tree=revision(source["tree"], STAGE),
                                     base_commit=revision(source["base_commit"], STAGE))
    build = _parse_build(fields["build"])
    entries = tuple(_parse_artifact(item) for item in artifacts)
    version = text(fields["version"], VERSION_RE, STAGE)
    build_tag = fields["build_tag"]
    if not isinstance(build_tag, str):
        raise VerificationError("candidate_build_tag_mismatch", STAGE)
    return CandidateManifest(
        version=version, build_tag=build_tag,
        source=source_identity, build=build, artifacts=entries,
    )
