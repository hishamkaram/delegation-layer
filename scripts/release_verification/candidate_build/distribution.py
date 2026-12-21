"""Build and collect native archives and their checksums in one frozen clone."""

from __future__ import annotations

from pathlib import Path

from scripts.release_verification.candidate_build.plan import STAGE
from scripts.release_verification.candidate.inventory import CHECKSUMS_PATH
from scripts.release_verification.candidate.inventory import PLATFORMS
from scripts.release_verification.candidate.inventory import ArtifactKind
from scripts.release_verification.candidate.inventory import entry_limit
from scripts.release_verification.candidate.inventory import expected_inventory
from scripts.acceptance.evidence.source import VerificationError
from scripts.acceptance.evidence.source import _bounded_file_bytes
from scripts.release_verification.candidate_build.context import BuildContext, run
from scripts.release_verification.candidate_build.output import _copy_new


FETCH_TIMEOUT_SECONDS = 900


GORELEASER_TIMEOUT_SECONDS = 3600


PUEUE_ROOT = Path(".release") / "pueue"


def build_release_files(context: BuildContext) -> None:
    """Fetch the pinned Pueue bundle, then build every archive once without publishing."""
    run(context, "fetch-pueue", ["bash", "scripts/fetch-pueue-assets.sh", str(PUEUE_ROOT)],
        cwd=context.clone, timeout=FETCH_TIMEOUT_SECONDS)
    run(context, "goreleaser-release",
        [str(context.goreleaser), "release", "--clean", "--skip=publish"],
        cwd=context.clone, timeout=GORELEASER_TIMEOUT_SECONDS)


def collect_goreleaser_files(context: BuildContext) -> None:
    dist = context.clone / "dist"
    for path, kind, _os, _arch in expected_inventory(context.request.version):
        if kind in (ArtifactKind.ARCHIVE, ArtifactKind.CHECKSUMS):
            _copy_new(dist / path, context.output / path, entry_limit(kind), "goreleaser_output_missing")
    checksums = _bounded_file_bytes(context.output / CHECKSUMS_PATH,
                                    entry_limit(ArtifactKind.CHECKSUMS), "checksum_file_too_large")
    if len(checksums.splitlines()) != len(PLATFORMS):
        raise VerificationError("checksum_entries_not_exact", STAGE)
