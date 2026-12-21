"""Record candidate build identity and terminal outcome."""

from __future__ import annotations

from scripts.release_verification.candidate_build.plan import BuildRequest
from scripts.release_verification.candidate_build.plan import STAGE
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.receipt import set_failure


def new_build_receipt(request: BuildRequest) -> dict:
    return {
        "schema_version": 1, "kind": "development-candidate-build", "verdict": "in_progress",
        "stage": "initialize", "version": request.version, "commit": request.commit,
        "base_commit": request.base_commit, "commands": [], "artifact": {},
        "cleanup": {"status": "pending", "directory_identities": {}, "dispositions": {}, "errors": []},
        "failure": None,
        "unresolved_limits": [
            "Build only: no publication, native install or provider acceptance is claimed."],
    }


UNEXPECTED_ERROR_CODE = "build_unexpected_error"


def _record_outcome(receipt: dict, failure: BaseException | None, cleanup_failed: bool) -> None:
    if isinstance(failure, VerificationError):
        set_failure(receipt, failure.code, failure.stage)
    elif failure is not None:
        set_failure(receipt, UNEXPECTED_ERROR_CODE, STAGE)
        receipt["failure"]["exception"] = type(failure).__name__
    elif cleanup_failed:
        set_failure(receipt, "build_cleanup_failed", STAGE)
    else:
        receipt.update({"verdict": "pass", "stage": "complete"})
