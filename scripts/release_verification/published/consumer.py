"""Verify published channels under the original receipt lock."""

from __future__ import annotations

import re
import secrets
from pathlib import Path

from scripts.release_verification import storage
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.release_verification.auth import gh_environment
from scripts.release_verification.host import platform_identity
from scripts.release_verification.source import RELEASE_ENTRY
from scripts.release_verification.receipt import remember_directory
from scripts.release_verification.tag import resolve_release_identity
from scripts.release_verification.recovery import _replay_prepared_cleanup
from scripts.release_verification.cleanup import finish_gate
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.storage import receipt_lock
from scripts.release_verification.published.archive import load_archive_facts
from scripts.release_verification.published.archive import published_paths
from scripts.release_verification.published.contract import CHANNELS
from scripts.release_verification.published.contract import PublishedRequest
from scripts.release_verification.closure import UNRESOLVED_OWNERSHIP_CODES
from scripts.release_verification.published.facts import record_fact
from scripts.release_verification.published.homebrew import verify_homebrew_consumer
from scripts.release_verification.published.npm import verify_npm_consumer
from scripts.release_verification.ports import ConsumerPorts
from scripts.release_verification.ports import default_ports
from scripts.release_verification.layout import prepare_layout
from scripts.acceptance.evidence.source import fingerprint_sources
from scripts.release_verification.published.receipt import CLAIM, _new_published_receipt


_SEEDS = (RELEASE_ENTRY,)


def verify_published(request: PublishedRequest, *, ports: ConsumerPorts | None = None) -> int:
    """Verify one published channel; returns the process exit code (0 only on a proven pass)."""
    receipt_path = request.receipt.absolute()
    with receipt_lock(receipt_path):
        return _published_locked(request, receipt_path, ports or default_ports())


def _published_locked(request: PublishedRequest, receipt_path: Path, ports: ConsumerPorts) -> int:
    gate = f"published-{request.channel}"
    replayed = _replay_prepared_cleanup(
        receipt_path, gate=gate, claim=CLAIM, tag=request.tag, revision=request.source_revision)
    if replayed is not None:
        return replayed
    receipt = _new_published_receipt(request, gate)
    storage.write_receipt(receipt_path, receipt)
    owner, locations = DirectoryOwner(), {}

    def action():
        try:
            _verify_channel(request, ports, receipt, owner, locations)
        except VerificationError as error:
            if error.code in UNRESOLVED_OWNERSHIP_CODES:
                receipt["published"]["unresolved_ownership"] = {
                    "stage": error.stage, "code": error.code,
                    "workspace": str(locations.get("assets", "")),
                }
            raise

    return finish_gate(receipt_path, receipt, owner, action, "remove", locations)


def _verify_channel(
        request: PublishedRequest, ports: ConsumerPorts, receipt: dict,
        owner: DirectoryOwner, locations: dict[str, Path]) -> None:
    if request.channel not in CHANNELS:
        raise VerificationError("published_channel_invalid", "validate-channel")
    if not re.fullmatch(r"[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+", request.repo):
        raise VerificationError("repository_invalid", "validate-repository")
    info = platform_identity()
    receipt["platform"] = info
    receipt["source_harness"] = fingerprint_sources(Path(__file__).resolve().parents[3], _SEEDS)
    archive = load_archive_facts(request, info)
    runner, _, _ = published_paths(request)
    receipt["release_revision"] = archive.release_commit
    receipt["release_identity"] = {
        "repository": request.repo, "tag": request.tag, "ref": f"refs/tags/{request.tag}",
        "commit_sha": archive.release_commit,
    }
    receipt["artifact"] = {"archive_sha256": archive.archive_sha256}
    receipt["published"]["archive_binaries"] = archive.binaries.to_record()
    workspace = runner / f"delegation-layer-published-{request.channel}-{secrets.token_hex(6)}"
    token = owner.create("published consumer workspace", workspace, runner)
    remember_directory(receipt, token)
    locations["assets"] = workspace
    layout = prepare_layout(workspace.resolve())
    receipt["stage"] = f"verify-{request.channel}"
    if request.channel == "npm":
        github_env = gh_environment(auth_mode=request.github_auth)
        identity = resolve_release_identity(request.repo, request.tag, receipt, github_env)
        if identity["commit_sha"] != archive.release_commit:
            raise VerificationError("release_identity_changed", "resolve-release-identity")
        verify_npm_consumer(
            ports=ports, receipt=receipt, archive=archive, layout=layout, info=info,
            repo=request.repo, github_env=github_env)
    else:
        verify_homebrew_consumer(
            ports=ports, receipt=receipt, archive=archive, layout=layout, info=info, repo=request.repo)
    receipt["published"]["status"] = "verified"
    record_fact(receipt, "complete", True)
