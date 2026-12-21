"""Capacity admission, cohort accounting and running FIFO ownership."""

from __future__ import annotations
from pathlib import Path
import json
import os
import tempfile
import unittest
from unittest import mock
from scripts.acceptance.private_cli.leases import fifo as private_cli_leases
from scripts.acceptance.private_cli.leases import gate as fixture_gate
import scripts.acceptance.workspaces.cli as driver
import scripts.acceptance.workspaces.scenarios.application as scenario_application
import scripts.acceptance.workspaces.scenarios.capacity as scenario_capacity
import scripts.acceptance.workspaces.scenarios.operations as scenario_operations
from scripts.acceptance.workspaces.tests.driver.identities import BASE_OID
from scripts.acceptance.workspaces.tests.driver.identities import TASK_ID
from scripts.acceptance.workspaces.tests.driver.identities import WORKSPACE_ID


class AdmissionTests(unittest.TestCase):
    def test_capacity_waits_for_provider_fifo_after_preflight_launch(self):
        with tempfile.TemporaryDirectory() as temporary:
            base = Path(temporary)
            task = {"task_id": TASK_ID, "workspace_id": WORKSPACE_ID, "root_id": "e" * 32}
            preflight = {"task_id": TASK_ID, "pid": 101, "path": base / "preflight.fifo"}
            provider_path = base / "provider.fifo"
            provider = {"task_id": TASK_ID, "pid": 102, "path": provider_path}
            context = mock.Mock(spec=driver.WorkspaceContext)
            context.gate_path, context.state = base / "gate", base / "state"
            context.gates, context.cohorts = [], []
            context.waiter_directory, context.lease_nonce = base, "f" * 32
            published = False

            def specifications(*_arguments):
                return [provider if published else preflight]

            def publish_provider(_delay):
                nonlocal published
                os.mkfifo(provider_path, 0o600)
                published = True

            def acquire(candidates, _nonce):
                self.assertEqual(candidates, [provider])
                self.assertTrue(provider_path.exists())
                raise RuntimeError("expected provider cohort reached")

            with (
                mock.patch.object(fixture_gate.LockedReleaseGate, "acquire"),
                mock.patch.object(scenario_capacity, "_dispatch_capacity_one", return_value=task),
                mock.patch.object(scenario_capacity, "_adopt_workspace_container"),
                mock.patch.object(
                    scenario_capacity.private_cli_capacity_records,
                    "capacity_lease_specifications", side_effect=specifications,
                ),
                mock.patch.object(driver.time, "sleep", side_effect=publish_provider),
                mock.patch.object(private_cli_leases.LiveFIFOLeaseCohort, "acquire", side_effect=acquire) as cohort,
            ):
                with self.assertRaisesRegex(RuntimeError, "expected provider cohort reached"):
                    driver._run_capacity(context, 1, 1)
                cohort.assert_called_once()

    def test_capacity_failure_retains_completed_native_cohort_proof(self):
        context = mock.Mock(spec=driver.WorkspaceContext)
        context.state = Path("/missing-proof-root/state")
        context.source_baseline = {}
        context.native_proofs = []
        proof = {"scenario": "capacity", "counted_task_count": 200,
                 "lease_probe": "authenticated-native-cohort"}

        def failed_cleanup(_context, _count, _workers):
            context.native_proofs.append(proof)
            raise RuntimeError("cleanup observation failed")

        with tempfile.TemporaryDirectory() as temporary:
            receipt = Path(temporary) / "receipt.json"
            finalizer = driver.ReceiptFinalizer(receipt, [], {})
            with (
                mock.patch.object(scenario_application, "build_source_manifest", return_value={}),
                mock.patch.object(scenario_application, "_run_capacity", side_effect=failed_cleanup),
            ):
                with self.assertRaisesRegex(RuntimeError, "cleanup observation failed"):
                    driver._run(mock.Mock(scenario="capacity", parallel_tasks=200,
                                          dispatch_workers=16), finalizer, context)
            finalizer.finalize("failed", "cleanup observation failed", {"authorized": False})
            recorded = json.loads(receipt.read_text())
            self.assertEqual(recorded["verdict"], "failed")
            self.assertEqual(recorded["details"]["native_proofs"], [proof])

    def test_admission_does_not_watch_workspace_before_live_lease_proof(self):
        context = mock.Mock(spec=driver.WorkspaceContext)
        context.state, context.source = Path("/state"), Path("/source")
        context.workspace_budget = "5m"
        context.source_baseline = {"head": BASE_OID}
        context.command_lock = mock.MagicMock()
        context.attempted_task_ids = []
        predecessor = {"task_id": TASK_ID, "root_id": "e" * 32}
        response = {
            "task_id": TASK_ID, "root_id": "e" * 32, "parent_task_id": TASK_ID,
            "task_record": "created", "admission": "admitted",
            "workspace": {"id": WORKSPACE_ID, "state": "busy"},
        }
        with (
            mock.patch.object(driver.uuid, "uuid4", return_value=mock.Mock(hex=TASK_ID)),
            mock.patch.object(scenario_operations, "_control", return_value=(0, response)),
            mock.patch.object(scenario_operations, "_wait_workspace") as observe,
        ):
            first = driver._dispatch(context, Path("/brief"), task_budget="2s", fresh=True)
            followup = driver._continue(
                context, predecessor, brief=Path("/followup"), task_budget="2s")
        observe.assert_not_called()
        self.assertEqual(first["workspace"], response)
        self.assertEqual(followup["workspace"], response)


if __name__ == "__main__":
    unittest.main()
