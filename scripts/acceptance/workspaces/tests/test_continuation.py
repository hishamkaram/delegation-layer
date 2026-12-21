"""Commit and capture preservation across late work continuation."""

from __future__ import annotations
from pathlib import Path
import tempfile
import unittest
from scripts.acceptance.testing.record_fixtures import object_at
from unittest import mock
import scripts.acceptance.workspaces.scenarios.lineage as lineage
from scripts.acceptance.workspaces.scenarios.context import WorkspaceContext
from scripts.acceptance.workspaces.tests.ancestry import BASE_OID
from scripts.acceptance.workspaces.tests.ancestry import CHILD_ID
from scripts.acceptance.workspaces.tests.ancestry import FIRST_OPERATION
from scripts.acceptance.workspaces.tests.ancestry import HEAD_OID
from scripts.acceptance.workspaces.tests.ancestry import SECOND_OPERATION
from scripts.acceptance.workspaces.tests.ancestry import _capture_evidence
from scripts.acceptance.workspaces.tests.ancestry import _task_fixture


class LateWorkContinuationTests(unittest.TestCase):
    def test_exact_continuation_rejects_lost_commit_before_accepting_capture(self):
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary)
            context = mock.Mock(spec=WorkspaceContext)
            context.source = path
            context.brief_success_reuse = path / "brief.md"
            first_task = _task_fixture(CHILD_ID)
            second_task = _task_fixture("c" * 32)
            second_task["workspace_id"] = CHILD_ID
            second_task["workspace"] = {"workspace": {"id": CHILD_ID}}
            facts = lineage.CheckoutFacts(CHILD_ID, str(path), BASE_OID, "refs/delegate/base")
            first = lineage.TurnEvidence(first_task, {}, _capture_evidence(FIRST_OPERATION),
                                          {"conversation_id": "fixture-session"}, {})
            successor = lineage.TurnEvidence(second_task, {}, _capture_evidence(SECOND_OPERATION), {}, {})
            for observed_head in (HEAD_OID, BASE_OID):
                record: dict[str, object] = {}
                with (
                    self.subTest(head=observed_head),
                    mock.patch.object(lineage, "_immutable_task_snapshot", return_value={}),
                    mock.patch.object(lineage, "_continue", return_value=second_task) as continued,
                    mock.patch.object(lineage, "_settle_turn", return_value=successor),
                    mock.patch.object(lineage, "_validate_continuation_binding", return_value={}),
                    mock.patch.object(lineage, "_git_ok", return_value=(observed_head + "\n").encode()),
                    mock.patch.object(lineage, "_verify_snapshot_tree") as tree,
                    mock.patch.object(lineage, "_assert_immutable_task_snapshot"),
                ):
                    if observed_head != HEAD_OID:
                        with self.assertRaisesRegex(RuntimeError, "lost the unpushed worker commit"):
                            lineage._continue_late_work(context, record, first, facts, HEAD_OID)
                        self.assertNotIn("exact_continuation", record)
                        tree.assert_not_called()
                    else:
                        result = lineage._continue_late_work(context, record, first, facts, HEAD_OID)
                        self.assertIs(result, successor)
                        self.assertEqual(object_at(record, "exact_continuation")["worker_head"], HEAD_OID)
                        tree.assert_called_once_with(context, successor.capture["snapshot_ref"],
                                                      lineage.CONTINUED_TREE)
                    continued.assert_called_once_with(
                        context, first_task, brief=context.brief_success_reuse,
                        task_budget=lineage.SUCCESS_TASK_BUDGET,
                    )
                    self.assertEqual((path / lineage.EXTERNAL_FILE).read_bytes(), lineage.EXTERNAL_CONTENT)


if __name__ == "__main__":
    unittest.main()
