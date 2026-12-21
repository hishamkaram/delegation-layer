"""Own the locked acceptance replay, verdict recording and release cleanup."""

from __future__ import annotations

from pathlib import Path
import argparse

from scripts.release_verification import storage
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.release_verification.recovery import _replay_prepared_cleanup
from scripts.release_verification.cleanup import finish_gate
from scripts.release_verification.archive.evidence import _ArchiveEvidence
from scripts.release_verification.native.verdict import _native_case_hashes
from scripts.release_verification.native.verdict import _record_native_verdict
from scripts.release_verification.receipt import new_receipt
from scripts.release_verification.storage import receipt_lock
from scripts.release_verification.native.admission import _prepare_native_release
from scripts.release_verification.native.aggregate import _read_native_aggregate


def finalize_native(args: argparse.Namespace) -> int:
    receipt_path = Path(args.receipt).absolute()
    with receipt_lock(receipt_path):
        return _finalize_native_locked(args, receipt_path)


def _record_native_result(
        args: argparse.Namespace, receipt: dict, archive: _ArchiveEvidence,
        aggregate: dict, aggregate_hash: str, recorded_code: int,
        case_hashes: list[dict]) -> None:
    aggregate_status = aggregate["status"]
    aggregate_exit = aggregate["exit_code"]
    receipt["aggregate_receipt_sha256"] = aggregate_hash
    receipt["release_identity"] = archive.release_identity.copy()
    receipt["release_revision"] = archive.release_identity["commit_sha"]
    receipt["harness_revision"] = args.source_revision
    receipt["native_acceptance"] = {
        "claims_scope": "provider-permission-scenario-case-results-only",
        "aggregate_status": aggregate_status,
        "aggregate_exit_code": aggregate_exit,
        "aggregate_receipt_path": str(archive.aggregate_path.resolve()),
        "aggregate_receipt_sha256": aggregate_hash,
        "case_receipt_hashes": case_hashes,
        "blocked_scope": "authentication-or-prerequisite-only",
    }

    receipt["artifact"] = archive.artifact.copy()
    receipt["delegate_build_identity"] = archive.build.copy()
    receipt["default_path_observation"] = archive.observation.copy()
    receipt["archive_receipt_sha256"] = archive.receipt_sha256
    receipt["acceptance"] = {
        "command": ["./scripts/acceptance/native/aggregate.sh"], "outcome": args.acceptance_outcome,
        "exit_code": recorded_code, "binary_directory": str(archive.extracted.resolve()),
        "aggregate_status": aggregate_status,
    }


def _finalize_native_locked(args: argparse.Namespace, receipt_path: Path) -> int:
    replayed = _replay_prepared_cleanup(
        receipt_path, gate="native-acceptance", claim="native-acceptance-case-results",
        tag=args.tag, revision=args.source_revision,
    )
    if replayed is not None:
        return replayed
    receipt = new_receipt("native-acceptance", args.tag, args.source_revision)
    receipt["claim"] = "native-acceptance-case-results"
    receipt["claims_scope"] = "provider-permission-scenario-case-results-only"
    storage.write_receipt(receipt_path, receipt)
    owner, locations = DirectoryOwner(), {}

    def action():
        archive = _prepare_native_release(args, receipt_path, receipt, owner, locations)
        aggregate, aggregate_hash, recorded_code = _read_native_aggregate(args, archive)
        case_hashes = _native_case_hashes(aggregate, receipt)
        _record_native_result(
            args, receipt, archive, aggregate, aggregate_hash, recorded_code, case_hashes,
        )
        _record_native_verdict(aggregate, receipt)

    return finish_gate(receipt_path, receipt, owner, action, "remove", locations)
