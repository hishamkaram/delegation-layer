"""Capture ownership for busy and retained tasks."""

from __future__ import annotations
import json
from pathlib import Path
import tempfile
import unittest
import scripts.acceptance.workspaces.scenarios.lineage as lineage
from scripts.acceptance.workspaces.tests.ancestry import CHILD_ID
from scripts.acceptance.workspaces.tests.ancestry import FIRST_OPERATION
from scripts.acceptance.workspaces.tests.ancestry import ROOT_ID
from scripts.acceptance.workspaces.tests.ancestry import SECOND_OPERATION
from scripts.acceptance.workspaces.tests.ancestry import _write_capture


class TaskObservationTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.state = Path(self.directory.name)
        (self.state / "root.json").write_text(json.dumps({"root_id": ROOT_ID}))
        self.first = _write_capture(self.state, FIRST_OPERATION, CHILD_ID, "6" * 40)
        self.second = _write_capture(self.state, SECOND_OPERATION, CHILD_ID, "7" * 40)
        self.expected = lineage.verify_capture_receipt(self.state, self.first)

    def _response(self, capture, state="busy", **extra):
        workspace = {"id": CHILD_ID, "state": state}
        if capture is not None:
            workspace["capture"] = capture
        return {"workspace": workspace, **extra}

    def test_observation_binds_to_the_tasks_own_capture_while_workspace_is_busy(self):
        observed = lineage.verify_task_observation(
            self.state, self._response(self.first), self.expected, expected_state="busy",
        )
        self.assertEqual(observed["operation_id"], FIRST_OPERATION)
        self.assertEqual(observed["workspace_state"], "busy")

    def test_latest_workspace_capture_is_not_the_first_tasks_capture(self):
        with self.assertRaisesRegex(RuntimeError, "points to capture " + SECOND_OPERATION):
            lineage.verify_task_observation(
                self.state, self._response(self.second, state="retained"), self.expected,
            )

    def test_missing_capture_is_a_failure_not_a_pass(self):
        with self.assertRaisesRegex(RuntimeError, "omitted its workspace capture"):
            lineage.verify_task_observation(
                self.state, self._response(None), self.expected,
            )

    def test_busy_workspace_cannot_be_reported_as_retained(self):
        with self.assertRaisesRegex(RuntimeError, "reports workspace 'retained', not busy"):
            lineage.verify_task_observation(
                self.state, self._response(self.first, state="retained"), self.expected,
                expected_state="busy",
            )

    def test_continuation_requires_a_retained_workspace(self):
        offer = {"continuation": {"resumable": True}}
        with self.assertRaisesRegex(RuntimeError, "advertises continuation while workspace is 'busy'"):
            lineage.verify_task_observation(
                self.state, self._response(self.first, **offer), self.expected,
            )
        observed = lineage.verify_task_observation(
            self.state, self._response(self.first, state="retained", **offer), self.expected,
        )
        self.assertEqual(observed["workspace_state"], "retained")

    def test_tampered_artifact_bytes_fail_the_observation(self):
        patch = self.state / "workspace-operations" / FIRST_OPERATION / "artifacts" / "diff.patch"
        patch.write_bytes(b"x" * patch.stat().st_size)
        with self.assertRaisesRegex(RuntimeError, "artifact digest"):
            lineage.verify_task_observation(
                self.state, self._response(self.first), self.expected,
            )


if __name__ == "__main__":
    unittest.main()
