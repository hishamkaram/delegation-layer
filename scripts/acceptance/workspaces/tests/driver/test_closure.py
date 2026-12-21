"""Root closure requires settled workspace operations."""

from __future__ import annotations
from pathlib import Path
import time
import unittest
from unittest import mock
from scripts.acceptance.evidence import validation as evidence_validation
import scripts.acceptance.workspaces.cli as driver
from scripts.acceptance.private_cli import supervisor as private_supervisor
from scripts.acceptance.workspaces.tests.driver.identities import OPERATION_ID
from scripts.acceptance.workspaces.tests.driver.identities import TASK_ID


class ClosureTests(unittest.TestCase):
    def test_root_closure_waits_for_capture_after_provider_publication(self):
        context = mock.Mock(spec=driver.WorkspaceContext)
        context.state = Path("/state")
        proof = {"tasks": {TASK_ID: {}}, "workspace": {OPERATION_ID: {}}}
        pending = evidence_validation.AcceptanceFailure(
            "workspace operation lifetime owner is still active: " + OPERATION_ID)
        with (
            mock.patch.object(private_supervisor, "authorize_managed_lifetime_closure",
                              side_effect=[pending, proof]) as authorize,
            mock.patch.object(time, "sleep") as wait,
        ):
            self.assertEqual(driver._prove_lifetimes_closed(context, [TASK_ID]), proof)
        self.assertEqual(authorize.call_args_list, [
            mock.call(context.state, (TASK_ID,)), mock.call(context.state, (TASK_ID,)),
        ])
        wait.assert_called_once()

    def test_root_closure_deadline_retains_the_validation_failure(self):
        context = mock.Mock(spec=driver.WorkspaceContext)
        context.state = Path("/state")
        fault = evidence_validation.AcceptanceFailure("capture identity mismatch")
        with (
            mock.patch.object(private_supervisor, "authorize_managed_lifetime_closure",
                              side_effect=fault),
            mock.patch.object(time, "monotonic",
                              side_effect=[0, driver.WAIT_SECONDS]),
            mock.patch.object(time, "sleep") as wait,
        ):
            with self.assertRaisesRegex(RuntimeError, "closure remained incomplete.*capture identity mismatch") as raised:
                driver._prove_lifetimes_closed(context, [TASK_ID])
        self.assertIs(raised.exception.__cause__, fault)
        wait.assert_not_called()


if __name__ == "__main__":
    unittest.main()
