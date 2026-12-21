"""Classify observed destination mutation attempts, including uncertain failures."""

from __future__ import annotations

from pathlib import Path

from scripts.release_verification.publication.notes import release_notes_endpoint
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.publication.admission import STAGE, REPOSITORY


MUTATING_METHODS = frozenset({"POST", "PUT", "PATCH", "DELETE"})


READ_ONLY_POST = release_notes_endpoint(REPOSITORY)


def first_mutation_started(receipt: dict) -> bool:
    """Diagnostic only: report actual destination write attempts, including uncertain failures."""
    for record in receipt["commands"]:
        if not isinstance(record, dict):
            raise VerificationError("receipt_commands_invalid", STAGE)
        argv, method = record.get("argv"), record.get("method")
        if (record.get("name") == "github-api" and method in MUTATING_METHODS
                and (method, record.get("endpoint")) != ("POST", READ_ONLY_POST)):
            return True
        if isinstance(argv, list) and (argv[:3] == ["gh", "release", "upload"] or (
                len(argv) > 1 and isinstance(argv[0], str) and Path(argv[0]).name == "npm"
                and argv[1] == "publish")):
            return True
    return False
