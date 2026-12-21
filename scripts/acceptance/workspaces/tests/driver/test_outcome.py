"""Provider outcome, publication and capture verdicts."""

from __future__ import annotations
from pathlib import Path
import unittest
from unittest import mock
import scripts.acceptance.workspaces.cli as driver
import scripts.acceptance.workspaces.scenarios.application as scenario_application
import scripts.acceptance.workspaces.scenarios.lifecycle as scenario_lifecycle
from scripts.acceptance.workspaces.tests.driver.identities import BASE_OID
from scripts.acceptance.workspaces.tests.driver.identities import TASK_ID
from scripts.acceptance.workspaces.tests.driver.identities import WORKSPACE_ID


class OutcomeTests(unittest.TestCase):
    def test_lifecycle_failure_keeps_completed_scenario_evidence(self):
        context = mock.Mock(spec=driver.WorkspaceContext)
        context.state = Path("/missing-proof-root/state")
        context.source_baseline = {"head": BASE_OID}
        context.native_proofs = []
        finalizer = mock.Mock(spec=driver.ReceiptFinalizer)
        success = {"release": {"state": "released"}, "forget": {"state": "forgotten"}}
        with (
            mock.patch.object(scenario_application, "build_source_manifest", return_value={}),
            mock.patch.object(scenario_application, "_run_success", return_value=success),
            mock.patch.object(scenario_application, "_run_timeout", side_effect=RuntimeError("timeout proof failed")),
        ):
            with self.assertRaisesRegex(RuntimeError, "timeout proof failed"):
                driver._run(mock.Mock(scenario="lifecycle"), finalizer, context)
        self.assertIn(mock.call(lifecycle=success), finalizer.set_details.call_args_list)

    def test_reused_success_cannot_fabricate_capture_verdict(self):
        context = mock.Mock(spec=driver.WorkspaceContext)
        context.state = Path("/state")
        context.brief_success = Path("/brief-success")
        context.brief_success_reuse = Path("/brief-success-reuse")
        context.command_lock = mock.MagicMock()
        context.attempted_task_ids = []
        first = {
            "task_id": TASK_ID,
            "workspace_id": WORKSPACE_ID,
            "root_id": "e" * 32,
        }
        reused = {
            "task_id": "f" * 32,
            "workspace_id": WORKSPACE_ID,
            "root_id": "e" * 32,
        }
        with (
            mock.patch.object(scenario_lifecycle, "_dispatch", side_effect=[first, reused]),
            mock.patch.object(scenario_lifecycle, "_adopt_workspace_container"),
            mock.patch.object(scenario_lifecycle, "_await_task", return_value={"status": "done"}),
            mock.patch.object(scenario_lifecycle, "_collect_task", return_value={"status": "collected"}),
            mock.patch.object(
                scenario_lifecycle,
                "_wait_capture",
                side_effect=[
                    ({"workspace": {"state": "retained"}}, {"status": "captured"}),
                    RuntimeError("reused capture receipt unavailable"),
                ],
            ) as wait_capture,
            mock.patch.object(
                scenario_lifecycle, "read_json", return_value={"verdict": "committed"},
            ),
            mock.patch.object(
                scenario_lifecycle, "_prove_lifetimes_closed", return_value={"closed": True},
            ),
            mock.patch.object(
                scenario_lifecycle,
                "_provider_session",
                return_value={"provider": "pi:json", "conversation_id": driver.FIXTURE_SESSION},
            ),
            mock.patch.object(scenario_lifecycle, "_capture_roundtrip", return_value={
                "snapshot_ref": "ref",
                "operation_id": "a" * 32,
                "subject": {"id": TASK_ID},
            }),
            mock.patch.object(scenario_lifecycle, "verify_task_turn", return_value={
                "snapshot_ref": "ref", "subject": {"kind": "task", "id": TASK_ID},
            }),
        ):
            with self.assertRaisesRegex(RuntimeError, "reused capture receipt unavailable"):
                driver._run_success(context)
        self.assertEqual(wait_capture.call_count, 2)

    def test_success_verdict_requires_provider_outcome_and_capture(self):
        status = {"status": "done"}
        committed: dict[str, object] = {"verdict": "committed"}
        self.assertEqual(
            driver.classify_task_verdict(
                status, committed, "success",
                lifetime_closed=True, capture_status="captured",
            )["verdict"],
            "passed",
        )
        self.assertEqual(
            driver.classify_task_verdict(
                status, {"verdict": "rejected"}, "success",
                lifetime_closed=True, capture_status="captured",
            )["verdict"],
            "failed",
        )
        self.assertEqual(
            driver.classify_task_verdict(
                status, committed, "success",
                lifetime_closed=True, capture_status="unavailable",
            )["reason"],
            "workspace-capture-not-captured",
        )

    def test_timeout_verdict_keeps_outcome_authority_separate(self):
        self.assertEqual(
            driver.classify_task_verdict(
                {"status": "timed_out"},
                {"verdict": "rejected"},
                "timeout",
                lifetime_closed=True,
                capture_status="captured",
            )["verdict"],
            "passed",
        )
        self.assertEqual(
            driver.classify_task_verdict(
                {"status": "done"},
                {"verdict": "committed"},
                "timeout",
                lifetime_closed=True,
                capture_status="captured",
            )["reason"],
            "task-was-not-authoritatively-timed-out",
        )

    def test_timeout_without_publication_requires_native_continuation_and_closure(self):
        status = {
            "status": "timed_out", "task_id": TASK_ID, "publication": "unknown",
            "continuation": {
                "resumable": True, "mode": "native", "predecessor_task_id": TASK_ID,
            },
        }
        result = driver.classify_task_verdict(
            status, None, "timeout", lifetime_closed=True, capture_status="captured")
        self.assertEqual(result["verdict"], "passed")
        self.assertEqual(result["reason"],
                         "native-timeout-and-capture-proven-without-provider-publication")
        self.assertEqual(driver.classify_task_verdict(
            status, None, "timeout", lifetime_closed=False,
            capture_status="captured")["reason"], "native-lifetime-not-closed")
        status["continuation"]["predecessor_task_id"] = "f" * 32
        self.assertEqual(driver.classify_task_verdict(
            status, None, "timeout", lifetime_closed=True,
            capture_status="captured")["reason"], "timeout-continuation-not-proven")
        self.assertEqual(driver.classify_task_verdict(
            status, None, "success", lifetime_closed=True,
            capture_status="captured")["reason"], "outcome-verdict-missing")


if __name__ == "__main__":
    unittest.main()
