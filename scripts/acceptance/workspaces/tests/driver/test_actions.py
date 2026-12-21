"""Watch evidence and retry rules for accepted workspace operations."""

from __future__ import annotations
from pathlib import Path
import subprocess
import unittest
from unittest import mock
from scripts.acceptance.testing.record_fixtures import object_at
import scripts.acceptance.workspaces.cli as driver
import scripts.acceptance.workspaces.scenarios.operations as scenario_operations
import scripts.acceptance.workspaces.scenarios.workspace_operations as scenario_workspace_operations
from scripts.acceptance.workspaces.tests.driver.identities import OPERATION_ID
from scripts.acceptance.workspaces.tests.driver.identities import TASK_ID
from scripts.acceptance.workspaces.tests.driver.identities import WORKSPACE_ID


class ActionTests(unittest.TestCase):
    def test_workspace_watch_keeps_transport_budget_for_accepted_scheduling(self):
        context = mock.Mock(spec=driver.WorkspaceContext)
        context.state = Path("/state")

        def delayed_control(_context, arguments, *, timeout, **_options):
            # A valid accepted scheduling transaction takes longer than the
            # requested observation window, while remaining finitely bounded.
            if timeout < 20:
                raise subprocess.TimeoutExpired(arguments, timeout)
            return 0, {"workspace": {"id": WORKSPACE_ID, "state": "retained",
                                     "path": "/checkout"}}

        with mock.patch.object(scenario_operations, "_control", side_effect=delayed_control):
            response = driver._wait_workspace(context, WORKSPACE_ID, timeout=5)
        self.assertEqual(object_at(response, "workspace")["state"], "retained")

    def test_exit_three_is_pending_only_with_watch_evidence(self):
        self.assertEqual(
            driver.classify_control_response(
                3, {"workspace": {"state": "provisioning",
                                  "next_action": "watch_workspace"}},
            ),
            "pending",
        )
        self.assertEqual(
            driver.classify_control_response(
                3, {"workspace": {"state": "retained"}},
            ),
            "failed",
        )
        self.assertEqual(
            driver.classify_control_response(
                0, {"workspace": {"state": "retained"}},
            ),
            "ready",
        )

    def test_action_retry_is_distinct_from_an_accepted_pending_action(self):
        workspace = {
            "state": "busy", "reason_code": "requested_action_not_authorized",
            "next_action": "retry_release",
        }
        self.assertEqual(driver.classify_control_response(3, {"workspace": workspace}),
                         "not-authorized")
        workspace["operation_id"] = OPERATION_ID
        self.assertEqual(driver.classify_control_response(3, {"workspace": workspace}),
                         "failed")

    def test_negative_acknowledgement_waits_then_retries_exact_mutation(self):
        context = mock.Mock(spec=driver.WorkspaceContext)
        arguments = ["workspace", "release", WORKSPACE_ID, "--json"]
        rejected = {"workspace": {
            "id": WORKSPACE_ID, "state": "busy",
            "reason_code": "requested_action_not_authorized", "next_action": "retry_release",
        }}
        accepted = {"workspace": {
            "id": WORKSPACE_ID, "state": "cleanup_pending", "next_action": "watch_workspace",
        }}
        with (
            mock.patch.object(scenario_workspace_operations, "_control", side_effect=[(3, rejected), (3, accepted)]) as control,
            mock.patch.object(scenario_workspace_operations, "_wait_workspace") as observe,
        ):
            self.assertEqual(driver._workspace_mutation(
                context, arguments, action="release", workspace_id=WORKSPACE_ID,
                label="workspace-release", task_id=TASK_ID,
            ), (3, accepted))
        self.assertEqual(control.call_count, 2)
        self.assertEqual([call.args[1] for call in control.call_args_list], [arguments, arguments])
        observe.assert_called_once()
        self.assertEqual(observe.call_args.kwargs["state"], "retained")
        self.assertNotIn("operation_id", observe.call_args.kwargs)

    def test_accepted_helperless_forget_is_observed_without_repeating_mutation(self):
        context = mock.Mock(spec=driver.WorkspaceContext)
        context.state = Path("/state")
        pending = {"workspace": {
            "id": WORKSPACE_ID, "state": "forgetting", "next_action": "watch_workspace",
        }}
        finished = {"workspace": {"id": WORKSPACE_ID, "state": "forgotten"}}
        with (
            mock.patch.object(scenario_workspace_operations, "_control", return_value=(3, pending)) as control,
            mock.patch.object(scenario_workspace_operations, "_wait_workspace", return_value=finished) as observe,
        ):
            result = driver._forget_workspace(context, {"workspace_id": WORKSPACE_ID, "task_id": TASK_ID})
        self.assertEqual(result["forget_state"], "forgotten")
        self.assertEqual(control.call_count, 1)
        observe.assert_called_once()
        self.assertIsNone(observe.call_args.kwargs["operation_id"])
        self.assertEqual(observe.call_args.kwargs["state"], "forgotten")

    def test_exec_waits_for_recapture_after_command_success(self):
        context = mock.Mock(spec=driver.WorkspaceContext)
        context.state = Path("/state")
        pending = {"workspace": {
            "id": WORKSPACE_ID, "state": "busy", "next_action": "watch_workspace",
            "operation_id": OPERATION_ID,
        }}
        finished = {"workspace": {
            "id": WORKSPACE_ID, "state": "retained", "operation_id": OPERATION_ID,
            "operation": {"operation_id": OPERATION_ID, "status": "succeeded", "command_exit": 0},
        }}
        with (
            mock.patch.object(scenario_workspace_operations, "_control", return_value=(3, pending)),
            mock.patch.object(scenario_workspace_operations, "_wait_workspace", return_value=finished) as observe,
        ):
            driver._workspace_exec(context, {"workspace_id": WORKSPACE_ID, "task_id": TASK_ID})
        self.assertEqual(observe.call_args.kwargs["state"], "retained")


if __name__ == "__main__":
    unittest.main()
