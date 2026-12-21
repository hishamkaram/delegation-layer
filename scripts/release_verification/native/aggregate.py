"""Bind the recorded exit status, workflow result and native acceptance aggregate."""

from __future__ import annotations

import argparse

from scripts.acceptance.native_evidence.contract import EvidenceError
from scripts.acceptance.native_evidence.validation import validate_aggregate_receipt
from scripts.release_verification.archive.evidence import _ArchiveEvidence
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.native.outcome import exit_code


def _read_native_aggregate(
        args: argparse.Namespace, archive: _ArchiveEvidence) -> tuple[dict, str, int]:
    try:
        aggregate, aggregate_hash = validate_aggregate_receipt(
            archive.aggregate_path,
            expected_tag=args.tag,
            expected_source_revision=args.source_revision,
        )
    except EvidenceError as error:
        code = error.args[0] if error.args else "aggregate_receipt_invalid"
        raise VerificationError(code, "validate-aggregate-receipt") from None
    if aggregate.get("platform") not in (None, archive.platform):
        raise VerificationError("aggregate_platform_mismatch", "validate-aggregate-receipt")
    aggregate_status = aggregate.get("status")
    aggregate_exit = aggregate.get("exit_code")
    if aggregate_status not in {"PASS", "BLOCKED", "FAIL"} or type(aggregate_exit) is not int:
        raise VerificationError("aggregate_receipt_invalid", "validate-aggregate-receipt")
    recorded_code = exit_code(getattr(args, "exit_code_file", None))
    if recorded_code is None or recorded_code != aggregate_exit:
        raise VerificationError("native_acceptance_exit_mismatch", "validate-aggregate-receipt")
    if ((aggregate_exit == 0 and args.acceptance_outcome != "success")
            or (aggregate_exit != 0 and args.acceptance_outcome == "success")):
        raise VerificationError("native_acceptance_outcome_mismatch", "validate-aggregate-receipt")
    if args.acceptance_outcome in {"cancelled", "skipped"}:
        raise VerificationError("native_acceptance_outcome_incomplete", "validate-aggregate-receipt")
    return aggregate, aggregate_hash, recorded_code
