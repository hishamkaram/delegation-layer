"""Capture paths, artifact byte identity and checkout evidence."""

from __future__ import annotations
from pathlib import Path
import hashlib
import json
import os
import tempfile
import unittest
from unittest import mock
from scripts.acceptance.testing.record_fixtures import object_at
import scripts.acceptance.workspaces.cli as driver
import scripts.acceptance.workspaces.scenarios.workspace_operations as scenario_workspace_operations
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.processes.operations import Processes
from scripts.acceptance.workspaces.tests.driver.identities import BASE_OID
from scripts.acceptance.workspaces.tests.driver.identities import HEAD_OID
from scripts.acceptance.workspaces.tests.driver.identities import OPERATION_ID
from scripts.acceptance.workspaces.tests.driver.identities import SUBJECT_SHA
from scripts.acceptance.workspaces.tests.driver.identities import TASK_ID
from scripts.acceptance.workspaces.tests.driver.identities import TERMINATION_SHA
from scripts.acceptance.workspaces.tests.driver.identities import TREE_OID
from scripts.acceptance.workspaces.tests.driver.identities import WAIT_SHA
from scripts.acceptance.workspaces.tests.driver.identities import WORKSPACE_ID


class ArtifactTests(unittest.TestCase):
    def test_default_roundtrip_paths_are_separate_for_each_capture(self):
        with tempfile.TemporaryDirectory() as temporary:
            base = Path(temporary).resolve()
            context = mock.Mock(spec=driver.WorkspaceContext)
            context.base, context.source, context.state = base, base / "source", base / "state"
            context.owner = DirectoryOwner()
            captures: list[dict[str, object]] = [{"operation_id": operation, "snapshot_ref": "refs/delegate/" + operation,
                         "tree_oid": TREE_OID} for operation in ("a" * 32, "b" * 32)]

            def git_result(_context, arguments, _cwd, *, label):
                if arguments[0] == "clone":
                    (Path(arguments[-1]) / driver.FIXTURE_FILE).write_text("fixture workspace edit\n")
                return ((TREE_OID + "\n").encode() if label == "capture-roundtrip-tree" else b"")

            try:
                with (
                    mock.patch.object(scenario_workspace_operations, "verify_capture_receipt", side_effect=captures),
                    mock.patch.object(scenario_workspace_operations, "_git", return_value=(0, b"")),
                    mock.patch.object(scenario_workspace_operations, "_git_ok", side_effect=git_result),
                ):
                    for capture in captures:
                        self.assertEqual(driver._capture_roundtrip(context, capture), capture)
                for operation in ("a" * 32, "b" * 32):
                    self.assertTrue((base / ("capture-roundtrip-" + operation)).is_dir())
            finally:
                context.owner.rollback()

    def test_exact_ref_absence_is_distinct_from_lookup_failure(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve()
            source = root / "source"
            source.mkdir()
            owner = DirectoryOwner()
            environment = {key: value for key, value in os.environ.items() if not key.startswith("GIT_")}
            environment.update({"GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_NOSYSTEM": "1"})
            try:
                processes = Processes(root / "captures", environment=environment, owner=owner,
                                      environment_keys_only=True)
                git = driver._git_executable()
                processes.run("init", [git, "init", "--quiet", source], root)
                tree = processes.run("tree", [git, "-C", source, "mktree"], root, stdin=b"").output().decode().strip()
                reference = "refs/delegate/test-capture"
                processes.run("ref", [git, "-C", source, "update-ref", reference, tree], root)
                context = mock.Mock(spec=driver.WorkspaceContext)
                context.source, context.processes = source, processes
                self.assertEqual(driver._verify_ref(context, reference, "present", (0,)), 0)
                processes.run("remove", [git, "-C", source, "update-ref", "-d", reference, tree], root)
                self.assertEqual(driver._verify_ref(context, reference, "absent", (1,)), 1)
                (source / ".git" / reference).write_text("corrupt ref\n")
                with self.assertRaises(RuntimeError):
                    driver._verify_ref(context, reference, "corrupt", (1,))
                self.assertEqual(processes.pending(), [])
            finally:
                owner.rollback()

    def test_capture_verification_binds_artifact_bytes_and_ref(self):
        with tempfile.TemporaryDirectory() as temporary:
            state = Path(temporary)
            root_id = "e" * 32
            (state / "root.json").write_text(json.dumps({"root_id": root_id}))
            artifact_root = state / "workspace-operations" / OPERATION_ID / "artifacts"
            artifact_root.mkdir(parents=True)
            patch = b"diff --git a/managed b/managed\n"
            patch_path = artifact_root / "diff.patch"
            patch_path.write_bytes(patch)
            name_status = b"A\x00managed\x00"
            (artifact_root / "name-status.z").write_bytes(name_status)
            capture: dict[str, object] = {
                "status": "captured",
                "workspace_id": WORKSPACE_ID,
                "operation_id": OPERATION_ID,
                "termination_sha256": TERMINATION_SHA,
                "worker_wait_sha256": WAIT_SHA,
                "candidate": {
                    "workspace_id": WORKSPACE_ID,
                    "operation_id": OPERATION_ID,
                    "subject": {"kind": "task", "id": TASK_ID, "sha256": SUBJECT_SHA},
                    "base_oid": BASE_OID,
                    "observed_head": HEAD_OID,
                    "tree_oid": TREE_OID,
                    "snapshot_ref": "refs/delegate/" + root_id + "/workspaces/" + WORKSPACE_ID + "/captures/" + OPERATION_ID,
                    "object_format": "sha1",
                },
                "artifacts": [{
                    "name": "diff.patch",
                    "length": len(patch),
                    "sha256": hashlib.sha256(patch).hexdigest(),
                }, {
                    "name": "name-status.z",
                    "length": len(name_status),
                    "sha256": hashlib.sha256(name_status).hexdigest(),
                }],
            }
            evidence = driver.verify_capture_receipt(state, capture)
            self.assertEqual(evidence["operation_id"], OPERATION_ID)
            self.assertEqual(object_at(evidence, "artifacts", 0)["sha256"],
                             hashlib.sha256(patch).hexdigest())
            artifact = object_at(capture, "artifacts", 0)
            length = artifact["length"]
            if type(length) is not int:
                self.fail("fixture artifact length is not an integer")
            artifact["length"] = length + 1
            with self.assertRaisesRegex(RuntimeError, "artifact digest"):
                driver.verify_capture_receipt(state, capture)

    def test_capture_turn_artifacts_follow_the_turn_observation(self):
        with tempfile.TemporaryDirectory() as temporary:
            state = Path(temporary)
            root_id = "e" * 32
            (state / "root.json").write_text(json.dumps({"root_id": root_id}))
            artifact_root = state / "workspace-operations" / OPERATION_ID / "artifacts"
            artifact_root.mkdir(parents=True)
            files = {"diff.patch": b"diff --git a/managed b/managed\n",
                     "name-status.z": b"A\x00managed\x00", "turn-diff.patch": b"",
                     "turn-name-status.z": b"A\x00current-turn\x00"}
            descriptors = []
            for name, data in files.items():
                (artifact_root / name).write_bytes(data)
                descriptors.append({"name": name, "length": len(data), "sha256": hashlib.sha256(data).hexdigest()})

            def capture(turn, artifacts):
                candidate = {
                    "workspace_id": WORKSPACE_ID, "operation_id": OPERATION_ID,
                    "subject": {"kind": "task", "id": TASK_ID, "sha256": SUBJECT_SHA},
                    "base_oid": BASE_OID, "observed_head": HEAD_OID, "tree_oid": TREE_OID,
                    "snapshot_ref": "refs/delegate/" + root_id + "/workspaces/" + WORKSPACE_ID + "/captures/" + OPERATION_ID,
                    "object_format": "sha1",
                }
                if turn is not None:
                    candidate["turn"] = turn
                return {"status": "captured", "workspace_id": WORKSPACE_ID, "operation_id": OPERATION_ID,
                        "termination_sha256": TERMINATION_SHA, "worker_wait_sha256": WAIT_SHA,
                        "candidate": candidate, "artifacts": artifacts}

            observed = {"status": "observed", "content": "changed", "head": "unchanged", "index": "unchanged"}
            unavailable = {"status": "unavailable", "reason_code": "baseline_unavailable"}
            evidence = driver.verify_capture_receipt(state, capture(observed, descriptors))
            self.assertEqual({item["name"] for item in evidence["artifacts"]}, set(files))
            driver.verify_capture_receipt(state, capture(unavailable, descriptors[:2]))
            driver.verify_capture_receipt(state, capture(None, descriptors[:2]))
            for turn, artifacts in ((observed, descriptors[:3]), (unavailable, descriptors), (None, descriptors)):
                with self.assertRaisesRegex(RuntimeError, "turn artifacts"):
                    driver.verify_capture_receipt(state, capture(turn, artifacts))
            with self.assertRaisesRegex(RuntimeError, "duplicated"):
                driver.verify_capture_receipt(state, capture(observed, descriptors + descriptors[2:3]))


if __name__ == "__main__":
    unittest.main()
