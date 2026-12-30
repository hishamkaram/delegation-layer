"""Finalize verified gates and retain state on interrupted or failed closure."""

from __future__ import annotations

from pathlib import Path
import errno
import os
import sys

from scripts.release_verification import storage
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.directories.journal import cleanup_journal_digest
from scripts.acceptance.directories.journal import prepare_directory_cleanup
from scripts.acceptance.directories.journal import resume_directory_cleanup
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.authorization import _release_cleanup_authorization
from scripts.release_verification.receipt import set_failure


def _finish_removed_gate(
        path: Path, receipt: dict, owner: DirectoryOwner, target: dict,
        final_verdict: str, incidental_removed: list[str]) -> int:
    identities = receipt["cleanup"]["directory_identities"]
    journal = path.with_name(path.stem + ".cleanup.json")
    authorization = _release_cleanup_authorization(receipt, final_verdict, target)
    receipt["stage"] = "cleanup-prepared"
    receipt["verdict"] = "in_progress"
    receipt["failure"] = None
    receipt["proof"] = {
        "state": "committed",
        "authorization_sha256": authorization,
        "final_verdict": final_verdict,
    }
    receipt["cleanup"].update({
        "status": "prepared",
        "removed_paths": incidental_removed,
        "retained_paths": [],
        "transaction": {
            "journal_path": str(journal.absolute()),
            "authorization_sha256": authorization,
            "target_identity": target,
        },
    })
    receipt["completion"] = {"state": "prepared"}
    try:
        storage.write_receipt(path, receipt)
    except BaseException:
        owner.release()
        raise

    try:
        owner.release()
        prepare_directory_cleanup(
            journal,
            "release verification assets",
            target,
            Path(target["parent"]),
            authorization,
        )
        record = resume_directory_cleanup(journal, authorization, target)
        digest = cleanup_journal_digest(journal)
        if record.get("state") != "complete" or record.get("target") != target:
            raise RuntimeError("release cleanup did not reach its committed state")
    except (OSError, RuntimeError, ValueError):
        receipt["cleanup"]["status"] = "incomplete"
        receipt["cleanup"]["errors"].append("release_cleanup_failed")
        set_failure(receipt, "release_cleanup_failed", "cleanup")
        receipt["completion"] = {"state": "prepared"}
        storage.write_receipt(path, receipt)
        print("release verification failed: release_cleanup_failed (cleanup)", file=sys.stderr)
        return 1

    receipt["verdict"] = final_verdict
    receipt["stage"] = "complete"
    receipt["failure"] = None
    receipt["cleanup"].update({
        "status": "complete",
        "removed_paths": list(dict.fromkeys([*incidental_removed, *identities])),
        "retained_paths": [],
        "transaction": {
            **receipt["cleanup"]["transaction"],
            "journal_sha256": digest,
        },
    })
    receipt["completion"] = {"state": "complete"}
    storage.write_receipt(path, receipt)
    return 0


def _finish_retained_gate(
        path: Path, receipt: dict, owner: DirectoryOwner,
        error: VerificationError | None, final_verdict: str,
        incidental_removed: list[str], locations: dict[str, Path]) -> int:
    identities = receipt["cleanup"]["directory_identities"]
    try:
        owner.release()
    except Exception:
        receipt["cleanup"]["errors"].append("owned_directory_identity_check_failed")
        if error is None:
            error = VerificationError("release_cleanup_failed", "cleanup")

    paths = list(identities)
    if error is None:
        receipt["verdict"] = final_verdict
        receipt["stage"] = "complete"
        receipt["cleanup"].update({
            "status": "retained-for-native-acceptance",
            "removed_paths": incidental_removed,
            "retained_paths": paths,
        })
    else:
        step = receipt["stage"]
        set_failure(receipt, error.code, error.stage)
        receipt["cleanup"]["status"] = "retained-for-investigation"
        retained = paths + [str(item) for item in locations.values() if os.path.lexists(item)]
        receipt["cleanup"]["retained_paths"] = list(dict.fromkeys(
            item for item in retained if os.path.lexists(item)
        ))
    storage.write_receipt(path, receipt)
    if error is not None:
        # A shared client names itself as the stage; the step says which part of the gate used it.
        print(f"release verification failed: {error.code} ({error.stage}) during {step}", file=sys.stderr)
        return 1
    return 0


def _fault_label(fault: BaseException) -> str:
    """A secret-free label: an OSError's errno name, a verifier code, or the fault's type name."""
    if isinstance(fault, OSError):
        return errno.errorcode.get(fault.errno or 0, "unknown")
    if isinstance(fault, VerificationError):
        return fault.code
    return type(fault).__name__


def _retain_interrupted_gate(path: Path, receipt: dict, owner: DirectoryOwner,
                             interrupted: BaseException, locations: dict[str, Path]) -> None:
    """Retain every owned resource and record the failure of an interrupted action; never remove.

    The caller re-raises ``interrupted`` unchanged. A fault while retaining is only
    noted on it, so a retention cut short (for example inside the owner's release)
    is reported as incomplete rather than presented as finished.
    """
    try:
        _finish_retained_gate(path, receipt, owner, VerificationError("verification_interrupted", receipt["stage"]),
                              "fail", [], locations)
    except BaseException as secondary:
        interrupted.add_note("interrupted gate retention incomplete: " + _fault_label(secondary))


def finish_gate(path: Path, receipt: dict, owner: DirectoryOwner, action,
                cleanup_mode: str, locations: dict[str, Path]) -> int:
    error = None
    try:
        action()
    except VerificationError as caught:
        error = caught
    except Exception:
        error = VerificationError("verification_internal_error", receipt["stage"])
    except BaseException as interrupted:
        _retain_interrupted_gate(path, receipt, owner, interrupted, locations)
        raise

    identities = receipt["cleanup"]["directory_identities"]
    temporary = locations.get("isolated_home")
    incidental_removed = (
        [str(temporary)] if temporary is not None and not os.path.lexists(temporary) else []
    )
    final_verdict = "blocked" if receipt.get("verdict") == "blocked" else "pass"
    if error is None and cleanup_mode == "remove":
        assets = locations.get("assets")
        target = identities.get(str(assets.resolve())) if assets is not None else None
        if not isinstance(target, dict):
            error = VerificationError("release_cleanup_identity_missing", "cleanup")
        else:
            return _finish_removed_gate(
                path, receipt, owner, target, final_verdict, incidental_removed,
            )
    return _finish_retained_gate(
        path, receipt, owner, error, final_verdict, incidental_removed, locations,
    )
