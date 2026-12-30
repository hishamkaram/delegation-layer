"""Bind the native release gate to the successful archive receipt."""

from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path

from scripts.acceptance.evidence.source import VerificationError, REVISION_RE
from scripts.release_verification.contract import TAG_RE
from scripts.release_verification.defaults import EXPECTED_DEFAULT_STATE
from scripts.release_verification.transport.repeat import settled_attempts


@dataclass(frozen=True)
class _ArchiveEvidence:
    aggregate_path: Path
    extracted: Path
    platform: dict[str, str]
    release_identity: dict
    artifact: dict
    observation: dict
    build: dict
    receipt_sha256: str


def _validate_archive_header(
        archived: dict, tag: str, source_revision: str, repo: str | None,
        info: dict[str, str]) -> tuple[dict, str]:
    match = TAG_RE.fullmatch(tag)
    if (match is None or archived.get("claim") != "packaged-default-path"
            or archived.get("gate") != "native-acceptance" or archived.get("verdict") != "pass"
            or archived.get("tag") != tag or archived.get("package_version") != match.group(1)
            or archived.get("platform") != info
            or archived.get("harness_revision") != source_revision
            or archived.get("source_revision") != source_revision):
        raise VerificationError("archive_receipt_not_passing", "validate-archive-receipt")
    release_identity = archived.get("release_identity")
    if (not isinstance(release_identity, dict)
            or release_identity.get("tag") != tag
            or release_identity.get("ref") != f"refs/tags/{tag}"
            or (repo is not None
                and release_identity.get("repository") != repo)
            or not REVISION_RE.fullmatch(str(release_identity.get("commit_sha", "")))
            or archived.get("release_revision") != release_identity.get("commit_sha")):
        raise VerificationError("release_identity_unbound", "validate-archive-receipt")
    return release_identity, match.group(1)


def _validate_archived_default_path(archived: dict) -> dict:
    observation = archived.get("default_path_observation")
    if (not isinstance(observation, dict) or observation.get("path_source") != "PATH"
            or observation.get("command_name") != "delegate-default-supervisor-status"
            or observation.get("explicit_path_overrides") != []
            or (observation.get("state_before"), observation.get("observed_state"), observation.get("state_after"))
            != EXPECTED_DEFAULT_STATE
            or observation.get("delegate_pueue_config_override") != "unset"):
        raise VerificationError("default_path_observation_invalid", "validate-archive-receipt")
    commands = archived.get("commands")
    required_commands = {
        "delegate-version", "pueue-version", "pueued-version",
        "delegate-providers", "delegate-capabilities", "delegate-default-supervisor-status",
    }
    if not isinstance(commands, list):
        raise VerificationError("archive_receipt_inconclusive", "validate-archive-receipt")
    settled = settled_attempts(archived) - required_commands
    command_map = {row.get("name"): row for row in commands if isinstance(row, dict)}
    if (len(command_map) != len(commands) or not required_commands.issubset(command_map)
            or any(row.get("exit_code") != 0 for name, row in command_map.items() if name not in settled)
            or command_map["delegate-default-supervisor-status"].get("argv")
            != ["delegate", "supervisor", "status", "--json"]):
        raise VerificationError("archive_receipt_inconclusive", "validate-archive-receipt")
    return observation
