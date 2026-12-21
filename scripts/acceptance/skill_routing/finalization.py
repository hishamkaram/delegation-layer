"""Close private work before publishing the attempt receipt."""

import json
from scripts.acceptance.directories.operations import OwnedDirectory
from scripts.acceptance.directories.finalization import finalize_acceptance_artifacts
from scripts.acceptance.skill_routing.artifacts import _routing_artifact_digest
from scripts.acceptance.skill_routing.records import write_json


def _finalize_routing_attempt(run, owner, ownership, receipt) -> None:
    supervisor_closed = owner is None
    if owner is not None:
        try:
            owner.close()
            supervisor_closed = True
        except (OSError, ValueError, RuntimeError, KeyError):
            receipt.update(status="failed", reason="supervisor_cleanup_unproven")
    calls = run / "fixture/agent-calls.jsonl"
    if receipt["status"] == "unreviewed" and not calls.is_file():
        receipt.update(status="failed", reason="root_isolation_evidence_invalid")
    if calls.exists():
        try:
            if any(json.loads(line)["error"] is not None for line in calls.read_text().splitlines()):
                if receipt.get("reason") != "supervisor_cleanup_unproven":
                    receipt.update(status="failed", reason="root_isolation_violation")
        except (OSError, ValueError, KeyError, TypeError):
            if receipt.get("reason") != "supervisor_cleanup_unproven":
                receipt.update(status="failed", reason="root_isolation_evidence_invalid")
    owned_directories = ownership.transfer()
    candidate_raw_token = None if owner is None else getattr(owner.processes, "capture_root", None)
    raw_token = candidate_raw_token if isinstance(candidate_raw_token, OwnedDirectory) else None
    try:
        cleaned = finalize_acceptance_artifacts(
            run,
            supervisor_closed,
            owned_directories,
            receipt["status"] not in ("failed", "blocked"),
            raw_process_captures_token=raw_token,
        )
        if not cleaned and supervisor_closed:
            receipt.update(status="failed", reason="acceptance_artifact_cleanup_failed")
    except (OSError, RuntimeError, ValueError) as error:
        receipt.update(status="failed", reason="acceptance_artifact_cleanup_failed",
                       error_type=type(error).__name__)
    for name in ("stdout.txt", "stderr.txt", "plugin-fetch.jsonl", "plugin-first-fetch.json",
                 "fixture/agent-calls.jsonl", "fixture/calls.jsonl",
                 "fixture/routing-events.jsonl", "fixture/routing-state.json",
                 "fixture/upgrade-events.jsonl", "fixture/upgrade-state.json"):
        if (run / name).exists() or (run / name).is_symlink():
            try:
                receipt[name + "_sha256"] = _routing_artifact_digest(run, name)
            except (OSError, ValueError) as error:
                receipt["artifact_evidence_error_type"] = type(error).__name__
                if receipt["status"] != "failed":
                    receipt.update(status="failed", reason="acceptance_artifact_evidence_invalid")
    write_json(run / "receipt.json", receipt)
