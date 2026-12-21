"""Deliver a checked formula update, requiring acknowledgement and exact readback."""

from __future__ import annotations

import base64
import re
from pathlib import Path

from scripts.release_verification.candidate.observations import CandidateArtifact
from scripts.release_verification.candidate.locator import REPOSITORY_RE
from scripts.release_verification.candidate.manifest import ArtifactEntry
from scripts.release_verification.candidate.inventory import ArtifactKind
from scripts.release_verification.publication.contract import Delivery
from scripts.release_verification.publication.formula import TapFormula
from scripts.release_verification.publication.formula import decide_tap
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.transport.github import GitHubClient
from scripts.release_verification.published.skill import git_blob_sha
from scripts.release_verification.publication.branch import STAGE, FORMULA_PATH, _observe, _require_acknowledged
from scripts.release_verification.publication.workspace import _require_work_directory, _formula_bytes


TAP_REPOSITORY = "hishamkaram/homebrew-tap"


TAP_BRANCH = "main"


# A plain branch name: no ref namespace, path, revision or query syntax.
_BRANCH_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$")


def deliver_tap(artifact: CandidateArtifact, *, client: GitHubClient, work_directory: Path,
                tap_repository: str = TAP_REPOSITORY, branch: str = TAP_BRANCH) -> str:
    """Make the branch's formula the exact candidate formula; return its confirmed Git blob SHA."""
    entry = _formula_entry(artifact)
    if (not isinstance(tap_repository, str) or REPOSITORY_RE.fullmatch(tap_repository) is None
            or not isinstance(branch, str) or _BRANCH_RE.fullmatch(branch) is None or ".." in branch
            or branch.endswith(".lock")):
        raise VerificationError("candidate_tap_target_invalid", STAGE)
    _require_work_directory(work_directory, artifact.payload)
    formula = _formula_bytes(artifact.payload / entry.path, entry)
    observed = _observe(client, tap_repository, branch)
    plan = decide_tap(manifest=artifact.manifest, formula=formula, observed=observed)
    expected = git_blob_sha(formula)
    if plan.action is Delivery.SKIP:
        return expected
    # The bytes sent are re-read and re-checked against the manifest immediately before the PUT.
    payload = _formula_bytes(artifact.payload / entry.path, entry)
    body: dict[str, object] = {
        "message": f"delegation-layer {artifact.manifest.version}",
        "content": base64.b64encode(payload).decode("ascii"), "branch": branch,
    }
    if plan.base_blob_sha is not None:
        body["sha"] = plan.base_blob_sha
    reply = client.json_body(f"repos/{tap_repository}/contents/{FORMULA_PATH}", body, method="PUT",
                             body_path=work_directory / "tap-formula.json")
    _require_acknowledged(reply, expected)
    confirmed = _observe(client, tap_repository, branch)
    if (not isinstance(confirmed, TapFormula) or confirmed.blob_sha != expected
            or confirmed.content != payload):
        raise VerificationError("candidate_tap_readback_mismatch", STAGE)
    return expected


def _formula_entry(artifact: CandidateArtifact) -> ArtifactEntry:
    if not isinstance(artifact, CandidateArtifact):
        raise VerificationError("candidate_tap_artifact_invalid", STAGE)
    (entry,) = (item for item in artifact.manifest.artifacts if item.kind is ArtifactKind.HOMEBREW_FORMULA)
    return entry
