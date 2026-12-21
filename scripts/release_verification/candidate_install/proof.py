"""Bind an install proof to one loaded candidate under its owned receipt lock."""

from __future__ import annotations

from dataclasses import replace
from pathlib import Path

from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.release_verification.archive.extract import extract_archive
from scripts.release_verification.auth import gh_environment
from scripts.release_verification.executables import inspect_binaries
from scripts.release_verification.host import platform_identity
from scripts.release_verification.receipt import remember_directory
from scripts.release_verification.candidate.artifact import load_candidate_artifact
from scripts.release_verification.candidate_install.install import open_workspace
from scripts.release_verification.candidate_install.install import verify_candidate_install
from scripts.release_verification.candidate_install.bootstrap import InstalledBootstrapProbe
from scripts.release_verification.candidate_install.channels import CHANNEL_RULES
from scripts.release_verification.candidate_install.channels import INSTALLER_REPO_PATH
from scripts.release_verification.candidate_install.channels import WITNESS_ROLE_KINDS
from scripts.release_verification.candidate_install.contract import CandidateInstallRequest
from scripts.release_verification.cleanup import finish_gate
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.storage import receipt_lock
from scripts.release_verification.transport.github import GitHubClient
from scripts.release_verification.closure import UNRESOLVED_OWNERSHIP_CODES
from scripts.release_verification.ports import ConsumerPorts
from scripts.release_verification.ports import default_ports
from scripts.release_verification.published.source import fetch_skill_manifest
from scripts.release_verification.candidate_install.admission import STAGE, ProofRequest, require_output_dir, require_bootstrap_parent
from scripts.release_verification.candidate_install.export import EXPORT_STAGE, export_file
from scripts.release_verification.candidate_install.evidence import _new_proof_receipt
from scripts.release_verification.candidate_install.witness import installer_source, channel_files


RECEIPT_NAME = "receipt.json"


WORKSPACE_NAME = "workspace"


def prove_candidate_install(request: ProofRequest, *, ports: ConsumerPorts | None = None) -> int:
    """Prove one channel; returns the process exit code (0 only on a proven, cleaned-up pass)."""
    require_output_dir(request)
    request = replace(request, bootstrap_parent=require_bootstrap_parent(request))
    try:
        request.output_dir.mkdir(mode=0o700)
    except OSError:
        raise VerificationError("candidate_install_output_unavailable", STAGE) from None
    receipt_path = request.output_dir / RECEIPT_NAME
    with receipt_lock(receipt_path):
        return _prove_locked(request, receipt_path, ports or default_ports())


def _prove_locked(request: ProofRequest, receipt_path: Path, ports: ConsumerPorts) -> int:
    receipt = _new_proof_receipt(request, f"candidate-install-{request.channel.value}")
    owner, locations = DirectoryOwner(), {}

    def action() -> None:
        try:
            _prove(request, ports, receipt, owner, locations)
        except VerificationError as error:
            if error.code in UNRESOLVED_OWNERSHIP_CODES:
                receipt["candidate_install"]["unresolved_ownership"] = {
                    "stage": error.stage, "code": error.code,
                    "workspace": str(locations.get("assets", "")),
                }
            raise

    return finish_gate(receipt_path, receipt, owner, action, "remove", locations)


def _prove(request: ProofRequest, ports: ConsumerPorts, receipt: dict, owner: DirectoryOwner,
           locations: dict[str, Path]) -> None:
    bootstrap_parent = request.bootstrap_parent
    if bootstrap_parent is None:
        raise VerificationError("candidate_install_bootstrap_parent_invalid", STAGE)
    info = platform_identity()
    receipt["platform"] = info
    platform = (info["os"], info["arch"])
    receipt["stage"] = "load-candidate"
    github_env = gh_environment(auth_mode=request.github_auth)
    workspace = request.output_dir / WORKSPACE_NAME
    remember_directory(receipt, owner.create("candidate install workspace", workspace, request.output_dir))
    locations["assets"] = workspace
    payload = workspace / "payload"
    payload.mkdir(mode=0o700)
    artifact = load_candidate_artifact(GitHubClient(receipt, github_env), request.artifact_id,
                                       repository=request.repository,
                                       container=workspace / "candidate-artifact.zip", payload=payload)
    locator = artifact.locator
    manifest = artifact.manifest
    receipt.update({"tag": manifest.build_tag, "package_version": manifest.version})
    receipt["candidate_install"]["artifact"] = artifact.observation_record()
    receipt["stage"] = "inspect-candidate-archive"
    files = channel_files(manifest, payload, request.channel, platform)
    extracted = workspace / "extracted"
    extract_archive(files.archive, extracted, owner, receipt)
    inspect_binaries(extracted, receipt)
    rule = CHANNEL_RULES[request.channel]
    source = None
    if rule.installer_kind is None:
        receipt["stage"] = "read-source-installer"
        source = installer_source(receipt, checkout=request.checkout, manifest=manifest)
        installer = workspace / INSTALLER_REPO_PATH
        if export_file(installer, source) != source:
            raise VerificationError("candidate_install_evidence_readback_failed", EXPORT_STAGE)
    else:
        installer = dict(files.roles())[next(role for role, kind in WITNESS_ROLE_KINDS.items()
                                             if kind is rule.installer_kind)]
    skill: tuple[tuple[str, str], ...] = ()
    if files.package is not None:
        receipt["stage"] = "fetch-skill-manifest"
        skill = tuple(sorted(fetch_skill_manifest(
            ports, receipt, locator.repository, manifest.source.commit, github_env).digests().items()))
    install_request = CandidateInstallRequest(
        tag=manifest.build_tag, repo=locator.repository, installer=installer, files=files,
        skill=skill)
    layout = open_workspace(owner=owner, parent=workspace, receipt=receipt)
    receipt["candidate_install"]["bootstrap_parent"] = str(bootstrap_parent)
    probe = InstalledBootstrapProbe(receipt=receipt, locations=locations, parent=bootstrap_parent,
                                    cpu_guard=request.bootstrap_cpu_guard)
    facts = verify_candidate_install(install_request, ports=ports, probe=probe, receipt=receipt, layout=layout,
                                     info=info, channels=(request.channel.value,), onboarding=True)
    if tuple(observation.channel for observation in facts.installs) != (request.channel.value,):
        raise VerificationError("candidate_install_channel_mismatch", STAGE)
    receipt["candidate_install"].update({
        "status": "verified", "artifact_id": request.artifact_id,
        "installation": facts.to_record(),
    })
