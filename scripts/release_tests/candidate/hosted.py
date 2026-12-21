"""Fake GitHub CLI and metadata routes for hosted candidate loading."""

from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path

from scripts.acceptance.evidence.digests import sha
from scripts.release_verification.candidate.locator import CANDIDATE_WORKFLOW_PATH
from scripts.release_verification.candidate.locator import CandidateLocator
from scripts.release_verification.candidate.locator import candidate_artifact_name
from scripts.release_tests.candidate.identity import COMMIT, REPOSITORY, REPOSITORY_ID, WORKFLOW_ID, RUN_ID, RUN_ATTEMPT, ARTIFACT_ID


_FAKE_GH = """#!{python}
import json, os, sys
argv = sys.argv[1:]
endpoint = argv[7]
with open(os.environ["FIXTURE_LOG"], "a") as log:
    log.write(json.dumps({"endpoint": endpoint, "argv": argv}) + "\\n")
with open(os.environ["FIXTURE_ROUTES"]) as source:
    route = json.load(source).get(endpoint)
if route is None:
    sys.stderr.write("fixture: no route\\n")
    sys.exit(1)
if "file" in route:
    with open(route["file"], "rb") as source:
        while block := source.read(1 << 20):
            sys.stdout.buffer.write(block)
else:
    sys.stdout.buffer.write(json.dumps(route["json"]).encode())
"""


def locator(container: bytes, manifest: bytes, **changes) -> CandidateLocator:
    values = {"repository": REPOSITORY, "run_id": RUN_ID, "run_attempt": RUN_ATTEMPT,
              "artifact_id": ARTIFACT_ID, "artifact_archive_sha256": sha(container),
              "manifest_sha256": sha(manifest), **changes}
    return CandidateLocator(**values)


def metadata(size: int, digest: str, *, head_sha: str = COMMIT) -> dict[str, dict]:
    """GitHub replies for one exact candidate, keyed by reply kind."""
    return {
        "repository": {"id": REPOSITORY_ID, "full_name": REPOSITORY, "private": True},
        "workflow": {"id": WORKFLOW_ID, "name": "CI", "path": CANDIDATE_WORKFLOW_PATH, "state": "active"},
        "artifact": {
            "id": ARTIFACT_ID, "name": candidate_artifact_name(RUN_ID, RUN_ATTEMPT),
            "size_in_bytes": size, "digest": "sha256:" + digest, "expired": False,
            "workflow_run": {"id": RUN_ID, "repository_id": REPOSITORY_ID,
                             "head_repository_id": REPOSITORY_ID, "head_branch": "task",
                             "head_sha": head_sha}},
        "attempt": {
            "id": RUN_ID, "run_attempt": RUN_ATTEMPT, "workflow_id": WORKFLOW_ID, "head_sha": head_sha,
            "path": CANDIDATE_WORKFLOW_PATH, "status": "completed", "conclusion": "success",
            "repository": {"id": REPOSITORY_ID}, "head_repository": {"id": REPOSITORY_ID}},
    }


ENDPOINTS = {
    "repository": f"repos/{REPOSITORY}",
    "workflow": f"repos/{REPOSITORY}/actions/workflows/ci.yml",
    "artifact": f"repos/{REPOSITORY}/actions/artifacts/{ARTIFACT_ID}",
    "attempt": f"repos/{REPOSITORY}/actions/runs/{RUN_ID}",
}


DOWNLOAD = f"repos/{REPOSITORY}/actions/artifacts/{ARTIFACT_ID}/zip"


FULL_SEQUENCE = [*ENDPOINTS.values(), DOWNLOAD]


@dataclass(frozen=True)
class Served:
    """One container served by the fake ``gh`` and the locator a caller would trust."""

    container: Path
    locator: CandidateLocator
    files: dict[str, bytes]
    manifest: bytes
