"""Coordinate publication and cleanup under the owned receipt lock."""

from __future__ import annotations

from collections.abc import Mapping
from pathlib import Path

from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.release_verification.receipt import remember_directory
from scripts.release_verification.candidate.artifact import load_candidate_artifact
from scripts.release_verification.publication.github import prepare_release_assets
from scripts.release_verification.publication.github import publish_prepared_release
from scripts.release_verification.publication.npm import deliver_npm
from scripts.release_verification.publication.contract import ReleaseSubject
from scripts.release_verification.publication.preflight import require_publishable
from scripts.release_verification.publication.tap import deliver_tap
from scripts.release_verification.cleanup import finish_gate
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.receipt import new_receipt
from scripts.release_verification.storage import receipt_lock
from scripts.release_verification.filesystem import write_new_file
from scripts.release_verification.transport.github import GitHubClient
from scripts.release_verification.ports import ConsumerPorts
from scripts.release_verification.publication.admission import STAGE, HostedPublication
from scripts.release_verification.publication.output import require_output_dir
from scripts.release_verification.publication.mutation import first_mutation_started
from scripts.release_verification.publication.credentials import _environments


RECEIPT_NAME = "receipt.json"


WORKSPACE_NAME = "workspace"


def publish_candidate(request: HostedPublication, *, environment: Mapping[str, str], ports: ConsumerPorts) -> int:
    """One explicit invocation; matching completed destinations skip, conflicts refuse."""
    require_output_dir(request)
    output = request.output_dir.parent.resolve() / request.output_dir.name
    try:
        output.mkdir(mode=0o700)
    except OSError:
        raise VerificationError("candidate_publication_output_unavailable", STAGE) from None
    receipt_path = output / RECEIPT_NAME
    with receipt_lock(receipt_path):
        receipt = new_receipt(STAGE, "", request.run.commit)
        receipt["claim"] = "distribution-publication"
        receipt["publication"] = {"artifact_id": request.artifact_id, "status": "partial"}
        owner, locations = DirectoryOwner(), {}

        def action() -> None:
            try:
                _publish(request, output, environment=environment, ports=ports, receipt=receipt,
                         owner=owner, locations=locations)
            finally:
                receipt["publication"]["first_mutation_started"] = first_mutation_started(receipt)

        return finish_gate(receipt_path, receipt, owner, action, "remove", locations)


def _publish(request: HostedPublication, output: Path, *, environment: Mapping[str, str],
             ports: ConsumerPorts, receipt: dict, owner: DirectoryOwner, locations: dict[str, Path]) -> None:
    workspace = output / WORKSPACE_NAME
    npm_config = workspace / "npm"
    environments = _environments(environment, npm_config, resume_published=request.resume_published)
    client = GitHubClient(receipt, environments.github)
    receipt["stage"] = "load-distribution"
    remember_directory(receipt, owner.create("distribution publication workspace", workspace, output))
    locations["assets"] = workspace
    payload, requests = workspace / "payload", workspace / "requests"
    for directory in (payload, requests, npm_config):
        directory.mkdir(mode=0o700)
    for name, data in (("user.npmrc", environments.npm_user_config), ("global.npmrc", b"")):
        write_new_file(npm_config / name, data, path_code="publication_npm_config_invalid",
                       write_code="publication_npm_config_write_failed", stage=receipt["stage"])
    artifact = load_candidate_artifact(client, request.artifact_id, repository=request.run.repository,
                                       container=workspace / "distribution.zip", payload=payload)
    receipt["stage"] = "validate-ci"
    require_publishable(client, artifact)
    subject = ReleaseSubject(locator=artifact.locator, manifest=artifact.manifest)
    receipt.update({"tag": artifact.manifest.build_tag, "package_version": artifact.manifest.version})
    record = receipt["publication"]
    record["artifact"] = artifact.observation_record()
    receipt["stage"] = "prepare-release"
    prepared = prepare_release_assets(subject, artifact, client=client, ports=ports, work_directory=requests,
                                      resume_published=request.resume_published)
    receipt["stage"] = "publish-release"
    published = publish_prepared_release(subject, prepared, client=client, work_directory=requests,
                                         resume_published=request.resume_published)
    record["release_id"] = published.release_id
    receipt["stage"] = "deliver-npm"
    npm = deliver_npm(artifact, ports=ports, receipt=receipt, environment=environments.npm,
                      resume_published=request.resume_published)
    record["npm"] = {"version": npm.version, "integrity": npm.integrity}
    receipt["stage"] = "deliver-tap"
    record["tap_blob_sha"] = deliver_tap(
        artifact, client=GitHubClient(receipt, environments.tap), work_directory=requests)
    record["status"] = "delivered"
