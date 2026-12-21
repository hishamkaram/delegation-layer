"""Publish install evidence and read back the exact file."""

from __future__ import annotations

from pathlib import Path

from scripts.acceptance.evidence.bounded_files import BoundedReadError
from scripts.acceptance.evidence.bounded_files import read_bounded_regular_file
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.filesystem import write_new_file


EXPORT_STAGE = "export-install-proof"


def export_file(path: Path, data: bytes) -> bytes:
    """Write ``data`` to a new file and return the bytes read back from it; a failed write reads nothing."""
    write_new_file(path, data, path_code="candidate_install_evidence_unwritable",
                   write_code="candidate_install_evidence_write_failed", stage=EXPORT_STAGE)
    try:
        return read_bounded_regular_file(path, len(data))
    except BoundedReadError:
        raise VerificationError("candidate_install_evidence_readback_failed", EXPORT_STAGE) from None
