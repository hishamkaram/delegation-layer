"""Construct canonical workspace checkpoint requests, candidates and receipts."""

from __future__ import annotations

from scripts.acceptance.testing.record_fixtures import object_at
from scripts.acceptance.workspaces.specification import _canonical_operation_request_bytes


GO_ROOT = "1" * 32
GO_CHECKPOINT = "2" * 32
GO_REMOVAL = "a" * 32
DEADLINE = "2026-09-15T00:01:00Z"
BOOT = "linux:00000000-0000-4000-8000-000000000001"
OTHER_BOOT = "linux:00000000-0000-4000-8000-000000000002"


def go_request(kind: str) -> dict[str, object]:
    """Project contract operationFixture, the Go-owned historical request."""
    request: dict[str, object] = {
        "schema_version": 1, "root_id": GO_ROOT, "operation_id": GO_CHECKPOINT,
        "workspace_id": "3" * 32, "kind": kind,
        "subject": {"kind": "operation", "id": "4" * 32, "sha256": "5" * 64},
        "deadline": "2026-10-21T12:00:00Z", "worker_executable": "/fixture/delegate",
        "worker_sha256": "6" * 64,
        "supervisor": {
            "client_executable": "/fixture/pueue-client", "client_sha256": "7" * 64,
            "resolved_config_sha256": "8" * 64, "endpoint": "unix:/fixture/pueue.sock",
            "config_path": "/fixture/pueue.conf", "config_digest": "9" * 64,
            "observed_version": "fixture",
        },
    }
    if kind == "verify":
        request["arguments"] = ["make", "test"]
    if kind == "remove":
        request["discard"] = True
    return request


def ordinary_request(root: str = GO_ROOT, operation: str = GO_CHECKPOINT) -> dict[str, object]:
    request = go_request("checkpoint")
    request.update(root_id=root, operation_id=operation, workspace_id="", checkpoint={
        "kind": "ordinary", "cwd": "/repo/sub", "cwd_identity": {"device": 0, "inode": 3}})
    return request


def managed_request() -> dict[str, object]:
    request = go_request("checkpoint")
    object_at(request, "subject")["kind"] = "task"
    request["checkpoint"] = {"kind": "managed"}
    return request


def removal_request(checkpoint: str, checkpoint_digest: str, *, root: str = GO_ROOT,
                    operation: str = GO_REMOVAL) -> dict[str, object]:
    request = go_request("checkpoint-remove")
    request.update(root_id=root, operation_id=operation, workspace_id="", subject={
        "kind": "operation", "id": checkpoint, "sha256": checkpoint_digest})
    return request


def request_bytes(request: dict[str, object]) -> bytes:
    return _canonical_operation_request_bytes(
        request, str(request["root_id"]), str(request["operation_id"]))


def commit_payload(operation: str, request_digest: str, *, message: str = "Delegate checkpoint <&>",
                   tree: str = "c" * 40, parent: str = "b" * 40) -> str:
    return (f"tree {tree}\nparent {parent}\n"
            "author Delegate <delegate@localhost> 1761048000 +0000\n"
            "committer Delegate <delegate@localhost> 1761048000 +0000\n\n"
            f"{message}\n\nDelegate-Checkpoint: {operation}\n"
            f"Delegate-Checkpoint-Request: {request_digest}\n")


def ordinary_target() -> dict[str, object]:
    return {"source": {
        "Root": "/repo", "CommonDir": "/repo/.git", "GitDir": "/repo/.git", "RelativeCwd": "sub",
        "BaseOID": "a" * 40, "ObjectFormat": "sha1", "Dirty": True, "CommonDirInode": 2,
    }, "checkout_root": "/repo", "admin_dir": "/repo/.git"}


def managed_target() -> dict[str, object]:
    return {"source": {
        "Root": "/source", "CommonDir": "/source/.git", "GitDir": "/source/.git",
        "RelativeCwd": ".", "BaseOID": "A" * 40, "ObjectFormat": "sha1", "Dirty": False,
        "CommonDirDevice": 7, "CommonDirInode": 2,
    }, "checkout_root": "/container/workspace", "admin_dir": "/source/.git/worktrees/workspace"}


def candidate(request: dict[str, object], request_digest: str,
              target: dict[str, object]) -> dict[str, object]:
    operation = str(request["operation_id"])
    return {
        "schema_version": 1, "operation_id": operation, "request_sha256": request_digest,
        "target": target, "observed_head": "b" * 40, "index_sha256": "e" * 64,
        "tree_oid": "c" * 40, "commit_oid": "d" * 40,
        "snapshot_ref": f"refs/delegate/{request['root_id']}/checkpoints/{operation}",
        "commit_payload": commit_payload(operation, request_digest),
    }


def checkpointed_receipt(value: dict[str, object], termination: str, wait: str) -> dict[str, object]:
    return {"schema_version": 1, "operation_id": value["operation_id"],
            "request_sha256": value["request_sha256"], "status": "checkpointed",
            "candidate": value, "termination_sha256": termination, "worker_wait_sha256": wait}


def attempt(checkpoint: str, sequence: int, removal: str, removal_digest: str) -> dict[str, object]:
    return {"schema_version": 1, "checkpoint_id": checkpoint, "sequence": sequence,
            "operation_id": removal, "request_sha256": removal_digest}
