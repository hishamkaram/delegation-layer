"""Bind resolved native cases and apply the aggregate pass policy."""

from __future__ import annotations

from scripts.acceptance.evidence.source import VerificationError


def _native_case_hashes(aggregate: dict, receipt: dict) -> list[dict]:
    aggregate_cases = aggregate.get("cases")
    if not isinstance(aggregate_cases, list):
        raise VerificationError("aggregate_receipt_invalid", "validate-aggregate-receipt")
    expected = {name: value["path"] for name, value in receipt["binaries"].items()}
    for case in aggregate_cases:
        if not isinstance(case, dict):
            raise VerificationError("aggregate_receipt_invalid", "validate-aggregate-receipt")
        if case.get("status") != "PASS" or case.get("evidence_status") != "RESOLVED":
            continue
        identities = case.get("binary_identities")
        if (not isinstance(identities, dict) or identities.get("schema_version") != 2
                or identities.get("representation") != "installed-paths"
                or identities.get("state") != "complete" or identities.get("paths") != expected):
            raise VerificationError("native_case_binary_selection_mismatch", "validate-binary-identity")
    case_hashes = [
        {
            "case_id": case["case_id"], "provider": case["provider"],
            "permission": case["permission"], "scenario": case["scenario"],
            "status": case["status"], "exit_code": case["exit_code"],
            "evidence_status": case["evidence_status"],
            "receipt_path": case["receipt_path"], "receipt_sha256": case["receipt_sha256"],
        }
        for case in aggregate_cases if isinstance(case, dict)
    ]
    if len(case_hashes) != len(aggregate_cases):
        raise VerificationError("aggregate_receipt_invalid", "validate-aggregate-receipt")
    return case_hashes


def _record_native_verdict(aggregate: dict, receipt: dict) -> None:
    aggregate_status = aggregate["status"]
    if aggregate_status == "FAIL":
        failure_code = (
            "native_acceptance_failed"
            if aggregate.get("case_results_verdict") == "FAIL"
            else "native_acceptance_evidence_unresolved"
        )
        raise VerificationError(failure_code, "native-acceptance")
    if aggregate_status == "BLOCKED":
        policy = aggregate.get("policy")
        require_pass = isinstance(policy, dict) and policy.get("require_at_least_one_pass") is True
        if require_pass:
            raise VerificationError("native_acceptance_pass_required", "native-acceptance-policy")
        receipt["verdict"] = "blocked"
