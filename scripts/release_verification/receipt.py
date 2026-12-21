"""Initialize release gate receipts and record failure or owned directory identity."""

from __future__ import annotations

from scripts.acceptance.native_evidence.contract import MAX_AGGREGATE_BYTES
from scripts.release_verification.contract import TAG_RE


# Control reports remain scalar-sized. Release summaries use the canonical
# aggregate budget because they bind the complete finite native case matrix.
MAX_RELEASE_RECEIPT_BYTES = MAX_AGGREGATE_BYTES
MAX_RECEIPT = 32 * 1024


def new_receipt(kind: str, tag: str, revision: str) -> dict:
    match = TAG_RE.fullmatch(tag)
    return {
        "schema_version": 1, "executable_representation": "installed-paths-v1",
        "claim": "packaged-default-path", "gate": kind,
        "verdict": "in_progress", "stage": "initialize", "tag": tag,
        "package_version": match.group(1) if match else None,
        # source_revision is retained as a compatibility label for older
        # consumers; the distinct fields below are authoritative.
        "source_revision": revision, "harness_revision": revision, "release_revision": None,
        "release_identity": {},
        "platform": {}, "artifact": {}, "binaries": {}, "delegate_build_identity": {},
        "default_path_observation": {}, "commands": [], "source_harness": {},
        "cleanup": {"status": "pending", "removed_paths": [], "retained_paths": [],
                    "directory_identities": {}, "errors": []},
        "failure": None,
        "unresolved_limits": [
            "No authenticated provider acceptance or task execution." if kind == "archive-smoke"
            else "Native evidence covers only the providers and scenarios recorded by acceptance/native/aggregate.sh."
        ],
    }


def set_failure(receipt: dict, code: str, stage: str) -> None:
    receipt.update({"verdict": "fail", "stage": stage, "failure": {"code": code, "stage": stage}})


def remember_directory(receipt: dict, token) -> None:
    receipt["cleanup"]["directory_identities"][str(token.directory.resolve())] = {
        "path": str(token.directory.resolve()),
        "parent": str(token.parent.resolve()),
        "device": token.identity[0], "inode": token.identity[1],
        "parent_device": token.parent_identity[0], "parent_inode": token.parent_identity[1],
    }
