"""Stable lineage identities and the matching on-disk capture fixture."""

from __future__ import annotations
import hashlib
from pathlib import Path
from scripts.acceptance.workspaces.scenarios.model import CaptureEvidence
from scripts.acceptance.workspaces.scenarios.model import WorkspaceTask


ROOT_ID = "e" * 32


PARENT_ID = "a" * 32


CHILD_ID = "b" * 32


FIRST_OPERATION = "1" * 32


SECOND_OPERATION = "2" * 32


BASE_OID = "3" * 40


HEAD_OID = "4" * 40


def _task_fixture(task_id: str) -> WorkspaceTask:
    return {"task_id": task_id, "workspace_id": task_id, "root_id": ROOT_ID,
            "workspace": {"workspace": {"id": task_id}}}


def _capture_evidence(operation_id: str, workspace_id: str = CHILD_ID) -> CaptureEvidence:
    return {"operation_id": operation_id, "workspace_id": workspace_id, "root_id": ROOT_ID,
            "base_oid": BASE_OID, "observed_head": HEAD_OID, "tree_oid": "6" * 40,
            "snapshot_ref": "refs/delegate/" + ROOT_ID + "/workspaces/" + workspace_id
                            + "/captures/" + operation_id,
            "subject": {"kind": "task", "id": workspace_id, "sha256": "d" * 64}, "artifacts": []}


def _write_capture(
    state: Path, operation_id: str, workspace_id: str, tree: str,
) -> dict[str, object]:
    artifacts = state / "workspace-operations" / operation_id / "artifacts"
    artifacts.mkdir(parents=True, exist_ok=True)
    patch = ("diff --git a/" + operation_id + " b/" + operation_id + "\n").encode()
    (artifacts / "diff.patch").write_bytes(patch)
    name_status = b"M\x00tracked.txt\x00"
    (artifacts / "name-status.z").write_bytes(name_status)
    return {
        "status": "captured",
        "workspace_id": workspace_id,
        "operation_id": operation_id,
        "subject": {"kind": "task", "id": CHILD_ID, "sha256": "d" * 64},
        "termination_sha256": "4" * 64,
        "worker_wait_sha256": "5" * 64,
        "candidate": {
            "workspace_id": workspace_id,
            "operation_id": operation_id,
            "subject": {"kind": "task", "id": CHILD_ID, "sha256": "d" * 64},
            "base_oid": BASE_OID,
            "observed_head": HEAD_OID,
            "tree_oid": tree,
            "snapshot_ref": "refs/delegate/" + ROOT_ID + "/workspaces/" + workspace_id
                            + "/captures/" + operation_id,
            "object_format": "sha1",
        },
        "artifacts": [
            {"name": "diff.patch", "length": len(patch), "sha256": hashlib.sha256(patch).hexdigest()},
            {"name": "name-status.z", "length": len(name_status),
             "sha256": hashlib.sha256(name_status).hexdigest()},
        ],
    }
