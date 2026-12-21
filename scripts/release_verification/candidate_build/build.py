"""Build one immutable development candidate from a clean, committed checkout."""

from __future__ import annotations

from collections.abc import Mapping
from pathlib import Path

from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.evidence.digests import sha
from scripts.release_verification.receipt import remember_directory
from scripts.release_verification.candidate_build.context import BuildContext
from scripts.release_verification.candidate_build.distribution import build_release_files
from scripts.release_verification.candidate_build.distribution import collect_goreleaser_files
from scripts.release_verification.candidate_build.output import _require_exact_payload, observed_files
from scripts.release_verification.candidate_build.npm import pack_npm
from scripts.release_verification.candidate_build.formula import render_formula
from scripts.release_verification.candidate_build.bundles import verify_bundles
from scripts.release_verification.candidate_build.output import write_new
from scripts.release_verification.candidate_build.finalize import BuildOwners
from scripts.release_verification.candidate_build.finalize import settle
from scripts.release_verification.candidate_build.plan import STAGE
from scripts.release_verification.candidate_build.plan import BuildRequest
from scripts.release_verification.candidate_build.plan import build_manifest
from scripts.release_verification.candidate_build.package import require_package_version
from scripts.acceptance.evidence.source import child_environment
from scripts.release_verification.candidate_build.source import clone_frozen
from scripts.release_verification.candidate_build.source import preflight_source
from scripts.release_verification.candidate_build.tools import observe_build_inputs
from scripts.release_verification.candidate.inventory import MANIFEST_PATH
from scripts.release_verification.candidate.manifest import CandidateManifest
from scripts.release_verification.candidate.encoding import encode_manifest
from scripts.acceptance.evidence.source import MAX_SOURCE_FILE
from scripts.acceptance.evidence.source import VerificationError
from scripts.acceptance.evidence.source import _bounded_file_bytes
from scripts.release_verification.candidate_build.paths import BuildPaths, _require_disjoint_paths
from scripts.release_verification.candidate_build.receipt import new_build_receipt


def _create_owned(owner: DirectoryOwner, receipt: dict, label: str, directory: Path) -> None:
    try:
        remember_directory(receipt, owner.create(label, directory, directory.parent))
    except (OSError, RuntimeError):
        raise VerificationError("build_directory_unavailable", STAGE) from None


def _build(request: BuildRequest, paths: BuildPaths, context: BuildContext) -> CandidateManifest:
    tree = preflight_source(context.receipt, context.environment, request,
                            source_root=paths.source_root)
    _create_owned(context.owner, context.receipt, "candidate build clone", context.clone)
    clone_frozen(context.receipt, context.environment, request, source_root=paths.source_root,
                 clone=context.clone, tree=tree)
    require_package_version(
        _bounded_file_bytes(context.clone / "package.json", MAX_SOURCE_FILE, "package_json_unreadable"),
        request)
    inputs = observe_build_inputs(context, python=paths.python)
    build_release_files(context)
    collect_goreleaser_files(context)
    pack_npm(context)
    render_formula(context)
    verify_bundles(context)
    manifest = build_manifest(request, tree=tree, inputs=inputs, files=observed_files(context))
    manifest_bytes = encode_manifest(manifest)
    write_new(context.output / MANIFEST_PATH, manifest_bytes)
    _require_exact_payload(context, manifest_bytes)
    context.receipt.update({
        "tree": tree, "manifest_sha256": sha(manifest_bytes),
        "toolchains": {"go": inputs.toolchains.go, "goreleaser": inputs.toolchains.goreleaser,
                       "python": inputs.toolchains.python, "node": inputs.toolchains.node},
    })
    return manifest


def build_candidate(request: BuildRequest, paths: BuildPaths,
                    parent_environment: Mapping[str, str]) -> CandidateManifest:
    """Build the candidate, or raise leaving a settled receipt and no unproven deletion."""
    _require_disjoint_paths(paths)
    work = paths.work_dir.resolve()
    receipt = new_build_receipt(request)
    owners = BuildOwners(work=DirectoryOwner(), output=DirectoryOwner())
    context = BuildContext(
        request=request, receipt=receipt, environment=child_environment(parent_environment),
        clone=work / "clone", work=work, output=paths.output_dir.resolve(), owner=owners.work,
        goreleaser=paths.goreleaser)
    try:
        _create_owned(owners.work, receipt, "candidate build scratch", work)
        _create_owned(owners.output, receipt, "candidate payload", context.output)
        manifest = _build(request, paths, context)
    except BaseException as failure:
        settle(owners, receipt, paths.receipt_path, failure=failure)
        raise
    finalization_error = settle(owners, receipt, paths.receipt_path, failure=None)
    if finalization_error is not None:
        raise finalization_error
    return manifest
