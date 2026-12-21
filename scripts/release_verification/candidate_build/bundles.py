"""Verify each native archive, role and Go VCS stamp."""

from __future__ import annotations

from pathlib import Path

from scripts.release_verification.archive.extract import extract_archive
from scripts.release_verification.executables import inspect_binaries
from scripts.release_verification.archive.checksum import verify_checksum
from scripts.release_verification.candidate_build.stamps import VCS_STAMPED_BINARIES
from scripts.release_verification.candidate_build.stamps import require_vcs_identity
from scripts.release_verification.candidate.inventory import PLATFORMS
from scripts.release_verification.contract import expected_archive
from scripts.release_verification.candidate_build.context import BuildContext, run


INSPECT_TIMEOUT_SECONDS = 120


def _require_vcs_stamps(context: BuildContext, extracted: Path) -> None:
    for name in VCS_STAMPED_BINARIES:
        stamp = run(context, "go-version-m", ["go", "version", "-m", str(extracted / name)],
                    cwd=context.clone, timeout=INSPECT_TIMEOUT_SECONDS, capture=True)
        require_vcs_identity(stamp, context.request.commit)


def verify_bundles(context: BuildContext) -> None:
    """Prove each archive matches its checksum, contains the required roles and keeps the Go stamp."""
    for os_name, arch in PLATFORMS:
        name = expected_archive({"os": os_name, "arch": arch}, context.request.tag)
        archive = verify_checksum(context.output, name, context.receipt)
        extracted = context.work / f"extract-{os_name}-{arch}"
        extract_archive(archive, extracted, context.owner, context.receipt)
        inspect_binaries(extracted, {"binaries": {}})
        _require_vcs_stamps(context, extracted)
