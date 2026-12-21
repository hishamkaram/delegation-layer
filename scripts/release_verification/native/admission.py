"""Adopt only the release and aggregate directories proved by the archive receipt."""

from __future__ import annotations

from pathlib import Path
import argparse

from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.release_verification.host import platform_identity
from scripts.release_verification.archive.location import release_paths
from scripts.release_verification.receipt import remember_directory
from scripts.release_verification.archive.evidence import _ArchiveEvidence
from scripts.release_verification.archive.evidence import _validate_archive_header
from scripts.release_verification.archive.evidence import _validate_archived_default_path
from scripts.acceptance.evidence.source import REVISION_RE
from scripts.acceptance.evidence.source import VerificationError
from scripts.acceptance.evidence.source import _reject_parent_components
from scripts.release_verification.storage import read_receipt
from scripts.release_verification.source import source_fingerprint
from scripts.release_verification.archive.replay import _verify_archived_artifact, _verify_archived_binaries


def _native_aggregate_path(
        aggregate_argument: str | None, archive_receipt: str,
        assets: Path, locations: dict[str, Path]) -> Path:
    if not aggregate_argument:
        raise VerificationError("aggregate_receipt_missing", "validate-aggregate-receipt")
    _reject_parent_components(Path(aggregate_argument), "unsafe_aggregate_path")
    _reject_parent_components(Path(archive_receipt), "unsafe_archive_receipt_path")
    aggregate_path = Path(aggregate_argument).absolute()
    try:
        aggregate_path.resolve().relative_to(assets.resolve())
    except ValueError:
        pass
    else:
        raise VerificationError("aggregate_receipt_inside_cleanup_scope", "validate-aggregate-receipt")
    aggregate_root = aggregate_path.parent
    if not aggregate_root.is_dir() or aggregate_root.is_symlink():
        raise VerificationError("aggregate_receipt_missing_or_invalid", "validate-aggregate-receipt")
    locations["aggregate_root"] = aggregate_root
    return aggregate_path


def _adopt_archived_directories(
        archived: dict, receipt: dict, owner: DirectoryOwner,
        runner: Path, assets: Path, extracted: Path) -> None:
    asset_token = owner.adopt_created("release assets", assets, runner)
    recorded = archived.get("cleanup", {}).get("directory_identities", {})
    asset_identity = recorded.get(str(assets.resolve())) if isinstance(recorded, dict) else None
    if (not isinstance(asset_identity, dict)
            or asset_identity.get("path") != str(assets.resolve())
            or asset_identity.get("parent") != str(runner.resolve())
            or (asset_identity.get("device"), asset_identity.get("inode")) != asset_token.identity
            or (asset_identity.get("parent_device"), asset_identity.get("parent_inode"))
            != asset_token.parent_identity):
        raise VerificationError("release_directory_identity_changed", "validate-release-directory")
    remember_directory(receipt, asset_token)
    extracted_token = owner.adopt_created("release extraction", extracted, assets)
    extracted_identity = recorded.get(str(extracted.resolve())) if isinstance(recorded, dict) else None
    if (not isinstance(extracted_identity, dict)
            or extracted_identity.get("path") != str(extracted.resolve())
            or extracted_identity.get("parent") != str(assets.resolve())
            or (extracted_identity.get("device"), extracted_identity.get("inode"))
            != extracted_token.identity
            or (extracted_identity.get("parent_device"), extracted_identity.get("parent_inode"))
            != extracted_token.parent_identity):
        raise VerificationError("release_directory_identity_changed", "validate-release-directory")
    remember_directory(receipt, extracted_token)


def _prepare_native_release(
        args: argparse.Namespace, receipt_path: Path, receipt: dict,
        owner: DirectoryOwner, locations: dict[str, Path]) -> _ArchiveEvidence:
    runner, assets, extracted = release_paths(args, receipt_path)
    locations.update(assets=assets, extracted=extracted)
    if not REVISION_RE.fullmatch(args.source_revision):
        raise VerificationError("source_revision_invalid", "validate-source-revision")
    info = platform_identity()
    receipt["platform"] = info
    receipt["source_harness"] = source_fingerprint("native-acceptance")
    receipt["stage"] = "validate-archive-receipt"
    aggregate_argument = getattr(args, "aggregate_receipt", None)
    archived, archive_receipt_hash = read_receipt(Path(args.archive_receipt).absolute())
    release_identity, package_version = _validate_archive_header(
        archived, args.tag, args.source_revision, getattr(args, "repo", None), info,
    )
    aggregate_path = _native_aggregate_path(
        aggregate_argument, args.archive_receipt, assets, locations,
    )
    artifact = _verify_archived_artifact(archived, info, args.tag, assets, extracted)
    observation = _validate_archived_default_path(archived)
    _adopt_archived_directories(archived, receipt, owner, runner, assets, extracted)
    build = _verify_archived_binaries(archived, receipt, extracted, package_version)
    return _ArchiveEvidence(
        aggregate_path=aggregate_path,
        extracted=extracted,
        platform=info,
        release_identity=release_identity,
        artifact=artifact,
        observation=observation,
        build=build,
        receipt_sha256=archive_receipt_hash,
    )
