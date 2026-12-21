"""Bind cleanup proof to the exact terminal verdict and target identity."""

from __future__ import annotations

import hashlib
import json

from scripts.acceptance.evidence.source import VerificationError


def _release_cleanup_authorization(
        receipt: dict, final_verdict: str, target_identity: dict) -> str:
    immutable = {
        key: value for key, value in receipt.items()
        if key not in {"cleanup", "completion", "proof", "verdict", "stage", "failure"}
    }
    immutable["final_verdict"] = final_verdict
    immutable["cleanup_target_identity"] = target_identity
    data = json.dumps(
        immutable, sort_keys=True, separators=(",", ":"), allow_nan=False,
    ).encode()
    return hashlib.sha256(data).hexdigest()


def _release_cleanup_transaction(receipt: dict) -> tuple[dict, dict, str]:
    cleanup = receipt.get("cleanup")
    proof = receipt.get("proof")
    transaction = cleanup.get("transaction") if isinstance(cleanup, dict) else None
    if (not isinstance(cleanup, dict) or not isinstance(proof, dict)
            or proof.get("state") != "committed"
            or proof.get("final_verdict") not in {"pass", "blocked"}
            or not isinstance(proof.get("authorization_sha256"), str)
            or not isinstance(transaction, dict)
            or transaction.get("authorization_sha256") != proof["authorization_sha256"]
            or not isinstance(transaction.get("journal_path"), str)
            or not isinstance(transaction.get("target_identity"), dict)):
        raise VerificationError("release_cleanup_journal_invalid", "cleanup-replay")
    authorization = _release_cleanup_authorization(
        receipt, proof["final_verdict"], transaction["target_identity"],
    )
    if authorization != proof["authorization_sha256"]:
        raise VerificationError("release_cleanup_authorization_changed", "cleanup-replay")
    return cleanup, transaction, authorization
