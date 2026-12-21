"""Source and parent checkout binding at dispatch."""

from __future__ import annotations
from pathlib import Path
import unittest
from unittest import mock
import scripts.acceptance.workspaces.scenarios.operations as scenario_operations
from scripts.acceptance.workspaces.scenarios.context import WorkspaceContext
from scripts.acceptance.workspaces.tests.ancestry import BASE_OID
from scripts.acceptance.workspaces.tests.ancestry import CHILD_ID
from scripts.acceptance.workspaces.tests.ancestry import PARENT_ID
from scripts.acceptance.workspaces.tests.ancestry import ROOT_ID


class LineageDispatchTests(unittest.TestCase):
    def _dispatch_context(self):
        context = mock.Mock(spec=WorkspaceContext)
        context.state, context.source = Path("/state"), Path("/source")
        context.workspace_budget = "5m"
        context.source_baseline = {"head": BASE_OID}
        context.command_lock = mock.MagicMock()
        context.attempted_task_ids = []
        return context

    def _dispatch_arguments(self, context, **options):
        response = {"task_id": CHILD_ID, "root_id": ROOT_ID, "task_record": "created",
                    "admission": "admitted", "workspace": {"id": PARENT_ID, "state": "busy"}}

        def control(_context, _arguments, **kwargs):
            return (0, response) if kwargs["label"] == "dispatch" else (0, {})

        with (
            mock.patch.object(scenario_operations.uuid, "uuid4", return_value=mock.Mock(hex=CHILD_ID)),
            mock.patch.object(scenario_operations, "_control", side_effect=control) as controlled,
        ):
            task = scenario_operations._dispatch(
                context, Path("/brief"), task_budget="30s", **options)
        self.assertEqual(task["task_id"], CHILD_ID)
        self.assertEqual(context.attempted_task_ids, [CHILD_ID])
        context.add_task.assert_called_once_with(CHILD_ID)
        return controlled.call_args_list[0].args[1]

    def test_fresh_dispatch_defaults_to_the_source_and_baseline(self):
        arguments = self._dispatch_arguments(self._dispatch_context(), fresh=True)
        self.assertEqual(arguments[arguments.index("--cwd") + 1], "/source")
        self.assertEqual(arguments[arguments.index("--base") + 1], BASE_OID)
        self.assertEqual(arguments[arguments.index("--isolation") + 1], "git-worktree")

    def test_fresh_dispatch_can_start_from_a_managed_parent_checkout(self):
        arguments = self._dispatch_arguments(
            self._dispatch_context(), fresh=True, source="/c/a/checkout", base="9" * 40)
        self.assertEqual(arguments[arguments.index("--cwd") + 1], "/c/a/checkout")
        self.assertEqual(arguments[arguments.index("--base") + 1], "9" * 40)
        self.assertNotIn("--workspace", arguments)

    def test_workspace_reuse_without_identity_fails_before_recording_an_attempt(self):
        context = self._dispatch_context()
        with mock.patch.object(scenario_operations, "_control") as controlled:
            with self.assertRaisesRegex(RuntimeError, "workspace reuse dispatch lacks ID"):
                scenario_operations._dispatch(context, Path("/brief"), task_budget="30s", fresh=False)
        controlled.assert_not_called()
        self.assertEqual(context.attempted_task_ids, [])

    def test_workspace_reuse_cannot_override_source_or_base(self):
        for override in ({"source": "/c/a/checkout"}, {"base": BASE_OID}):
            context = self._dispatch_context()
            with self.subTest(override), mock.patch.object(scenario_operations, "_control") as controlled:
                with self.assertRaisesRegex(RuntimeError, "cannot override"):
                    scenario_operations._dispatch(
                        context, Path("/brief"), task_budget="30s", fresh=False,
                        workspace_id=PARENT_ID, **override)
                controlled.assert_not_called()
            self.assertEqual(context.attempted_task_ids, [])


if __name__ == "__main__":
    unittest.main()
