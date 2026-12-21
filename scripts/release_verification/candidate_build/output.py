"""Create candidate output files and observe the final payload."""

from __future__ import annotations

from pathlib import Path

from scripts.release_verification.candidate_build.plan import STAGE
from scripts.release_verification.candidate.inventory import entry_limit
from scripts.release_verification.candidate.inventory import expected_inventory
from scripts.acceptance.evidence.source import VerificationError
from scripts.acceptance.evidence.source import _bounded_file_bytes
from scripts.release_verification.fingerprint import bounded_fingerprint
from scripts.release_verification.candidate_build.context import BuildContext
from scripts.release_verification.candidate.inventory import MANIFEST_PATH
from scripts.release_verification.candidate.encoding import parse_manifest
from scripts.release_verification.candidate.inventory import payload_paths
from scripts.acceptance.evidence.source import MAX_SOURCE_FILE


def write_new(path: Path, data: bytes) -> None:
    try:
        with path.open("xb") as handle:
            handle.write(data)
        path.chmod(0o644)
    except OSError:
        raise VerificationError("candidate_output_unwritable", STAGE) from None


def _copy_new(source: Path, destination: Path, limit: int, code: str) -> None:
    write_new(destination, _bounded_file_bytes(source, limit, code))


def observed_files(context: BuildContext) -> dict[str, tuple[int, str]]:
    """Return (size, sha256) of every inventory file, read once from the output directory."""
    files = {}
    for path, kind, _os, _arch in expected_inventory(context.request.version):
        fingerprint = bounded_fingerprint(context.output / path, entry_limit(kind), "candidate_output_unreadable")
        files[path] = (fingerprint.size, fingerprint.sha256)
    return files


def _require_exact_payload(context: BuildContext, manifest_bytes: bytes) -> None:
    names = tuple(sorted(child.name for child in context.output.iterdir()))
    if names != payload_paths(context.request.version):
        raise VerificationError("candidate_payload_not_exact", STAGE)
    written = _bounded_file_bytes(context.output / MANIFEST_PATH, MAX_SOURCE_FILE,
                                  "candidate_output_unreadable")
    manifest = parse_manifest(written)
    observed = observed_files(context)
    if written != manifest_bytes or any(
            observed[entry.path] != (entry.size, entry.sha256) for entry in manifest.artifacts):
        raise VerificationError("candidate_payload_changed", STAGE)
