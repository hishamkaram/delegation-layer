"""Verify one archive and own its temporary home under the receipt lock."""

from __future__ import annotations

from pathlib import Path
import argparse
import re
import secrets

from scripts.release_verification import storage
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.release_verification.defaults import exercise_default_path
from scripts.release_verification.archive.extract import extract_archive
from scripts.release_verification.auth import gh_environment
from scripts.release_verification.executables import inspect_binaries
from scripts.release_verification.host import platform_identity
from scripts.release_verification.archive.location import release_paths
from scripts.release_verification.receipt import remember_directory
from scripts.release_verification.tag import resolve_release_identity
from scripts.release_verification.transport.repeat import repeatable_read
from scripts.release_verification.archive.checksum import verify_checksum
from scripts.release_verification.recovery import _replay_prepared_cleanup
from scripts.release_verification.cleanup import finish_gate
from scripts.acceptance.evidence.source import command
from scripts.acceptance.evidence.source import REVISION_RE
from scripts.release_verification.contract import TAG_RE
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.contract import expected_archive
from scripts.release_verification.receipt import new_receipt
from scripts.release_verification.storage import receipt_lock
from scripts.release_verification.source import source_fingerprint


def verify(args: argparse.Namespace) -> int:
    receipt_path = Path(args.receipt).absolute()
    with receipt_lock(receipt_path):
        return _verify_locked(args, receipt_path)


def _verify_locked(args: argparse.Namespace, receipt_path: Path) -> int:
    replayed = _replay_prepared_cleanup(
        receipt_path, gate=args.mode, claim="packaged-default-path",
        tag=args.tag, revision=args.source_revision,
    )
    if replayed is not None:
        return replayed
    receipt = new_receipt(args.mode, args.tag, args.source_revision)
    storage.write_receipt(receipt_path, receipt)
    owner = DirectoryOwner()
    locations = {}
    auth_mode = getattr(args, "github_auth", "environment")

    def action():
        runner, assets, extracted = release_paths(args, receipt_path)
        locations.update(assets=assets, extracted=extracted)
        if not TAG_RE.fullmatch(args.tag) or not REVISION_RE.fullmatch(args.source_revision):
            raise VerificationError("release_identity_invalid", "validate-release-identity")
        if not re.fullmatch(r"[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+", args.repo):
            raise VerificationError("repository_invalid", "validate-repository")
        info = platform_identity()
        receipt["platform"] = info
        receipt["source_harness"] = source_fingerprint(args.mode)
        release_identity = resolve_release_identity(args.repo, args.tag, receipt, gh_environment(auth_mode=auth_mode))
        receipt["release_identity"] = release_identity
        receipt["release_revision"] = release_identity["commit_sha"]
        receipt["harness_revision"] = args.source_revision
        name = expected_archive(info, args.tag)
        if args.mode == "archive-smoke":
            token = owner.create("release assets", assets, runner)
        else:
            if not assets.is_dir():
                raise VerificationError("release_assets_missing", "prepare-assets")
            token = owner.adopt_created("release assets", assets, runner)
        remember_directory(receipt, token)
        if args.mode == "archive-smoke":
            # A repeated download replaces what an interrupted one left in this gate's own directory.
            repeatable_read(command, receipt, "github-release-download", [
                "gh", "release", "download", args.tag, "--repo", args.repo, "--clobber",
                "--pattern", name, "--pattern", "checksums.txt", "--dir", str(assets),
            ], gh_environment(auth_mode=auth_mode), budget=120)
        receipt["stage"] = "verify-checksum"
        archive = verify_checksum(assets, name, receipt)
        receipt["stage"] = "extract-archive"
        extract_archive(archive, extracted, owner, receipt)
        paths = inspect_binaries(extracted, receipt)
        _exercise_in_owned_home(paths, extracted=extracted, receipt=receipt, info=info, assets=assets,
                                locations=locations)

    return finish_gate(receipt_path, receipt, owner, action,
                       "remove" if args.mode == "archive-smoke" else "retain", locations)


def _exercise_in_owned_home(paths: dict[str, Path], *, extracted: Path, receipt: dict, info: dict[str, str],
                            assets: Path, locations: dict[str, Path]) -> None:
    """Exercise the packaged CLI under a private HOME that only a completed exercise removes.

    A failed or interrupted exercise may leave a child whose closure is unproven, so its
    HOME is retained with the assets for ``finish_gate`` to report, never deleted on unwind.
    """
    home = assets / f"delegate-release-home-{secrets.token_hex(6)}"
    home_owner = DirectoryOwner()
    home_owner.create("isolated release home", home, assets)
    locations["isolated_home"] = home
    receipt["stage"] = "exercise-packaged-cli"
    try:
        exercise_default_path(paths, extracted, receipt, receipt["package_version"], info, home)
    except BaseException:
        try:
            home_owner.release()
        except (OSError, RuntimeError):
            receipt["cleanup"]["errors"].append("owned_directory_identity_check_failed")
        raise
    try:
        home_owner.rollback()
    except (OSError, RuntimeError):
        raise VerificationError("release_cleanup_failed", "cleanup-isolated-home") from None
