"""Retention of completed lineage stages on downstream failure."""

from __future__ import annotations
from pathlib import Path
import tempfile
import unittest
from scripts.acceptance.testing.record_fixtures import object_at
from unittest import mock
import scripts.acceptance.workspaces.scenarios.lineage as lineage
from scripts.acceptance.workspaces.scenarios.context import WorkspaceContext
from scripts.acceptance.workspaces.scenarios.lifecycle import SuccessfulTaskEvidence
from scripts.acceptance.workspaces.tests.ancestry import BASE_OID
from scripts.acceptance.workspaces.tests.ancestry import FIRST_OPERATION
from scripts.acceptance.workspaces.tests.ancestry import PARENT_ID
from scripts.acceptance.workspaces.tests.ancestry import ROOT_ID
from scripts.acceptance.workspaces.tests.ancestry import _capture_evidence
from scripts.acceptance.workspaces.tests.ancestry import _task_fixture


class LineageStageRecordTests(unittest.TestCase):
    def _context(self, path):
        context = mock.Mock(spec=WorkspaceContext)
        context.source_baseline = {"head": BASE_OID}
        context.state = path / "state"
        context.brief_success = path / "brief-success.md"
        return context

    def _parent(self, path):
        workspace = {"id": PARENT_ID, "path": str(path), "base_oid": BASE_OID,
                     "base_ref": "refs/delegate/" + ROOT_ID + "/workspaces/" + PARENT_ID + "/base"}
        return SuccessfulTaskEvidence(
            task=_task_fixture(PARENT_ID),
            status={}, workspace={"workspace": workspace}, capture={}, outcome={}, closure={},
            session={}, capture_evidence=_capture_evidence(FIRST_OPERATION, PARENT_ID),
        )

    def test_child_admission_refusal_names_its_stage_and_keeps_the_parent_record(self):
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary)
            checkout = path / "parent-checkout"
            checkout.mkdir()
            record: dict[str, object] = {}
            refusal = RuntimeError("task admission failed: source overlaps managed container")
            with (
                mock.patch.object(lineage, "_run_first_success", return_value=self._parent(checkout)),
                mock.patch.object(lineage, "_dispatch", side_effect=refusal),
            ):
                with self.assertRaisesRegex(RuntimeError, "source overlaps managed container"):
                    lineage._run_lineage(self._context(path), record)
            self.assertEqual(record["completed_stages"], ["parent-captured"])
            self.assertEqual(record["current_stage"], "child-first-turn")
            self.assertEqual(object_at(record, "parent", "checkout")["workspace_id"], PARENT_ID)

    def test_parent_pinned_to_another_base_stops_before_any_child_dispatch(self):
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary)
            context = self._context(path)
            context.source_baseline = {"head": "9" * 40}
            with (
                mock.patch.object(lineage, "_run_first_success", return_value=self._parent(path)),
                mock.patch.object(lineage, "_dispatch") as dispatch,
            ):
                with self.assertRaisesRegex(RuntimeError, "different base commit"):
                    lineage._run_lineage(context, {})
            dispatch.assert_not_called()


    def test_parent_turn_refusal_stops_before_any_child_dispatch(self):
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary)
            context = self._context(path)
            record = {}
            with (
                mock.patch.object(lineage, "_run_first_success",
                                  side_effect=RuntimeError("fresh task turn was not observed")),
                mock.patch.object(lineage, "_dispatch") as dispatch,
            ):
                with self.assertRaisesRegex(RuntimeError, "not observed"):
                    lineage._run_lineage(context, record)
            self.assertEqual(record["completed_stages"], [])
            self.assertEqual(record["current_stage"], "parent-captured")
            dispatch.assert_not_called()


if __name__ == "__main__":
    unittest.main()
