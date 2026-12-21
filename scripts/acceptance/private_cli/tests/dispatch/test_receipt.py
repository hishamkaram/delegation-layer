"""Dispatch worker selection, capacity results and final receipts."""

from contextlib import ExitStack, redirect_stdout
import io
import json
from pathlib import Path
import sys
import tempfile
from unittest.mock import patch
import pathlib
import shutil
from scripts.acceptance.directories import operations as directories_operations
from scripts.acceptance.private_cli.leases import gate as fixture_gate
from scripts.acceptance.private_cli import application as application_impl
from scripts.acceptance.private_cli import finalization as finalization_impl
from scripts.acceptance.private_cli import initial as initial_impl
from scripts.acceptance.private_cli.capacity import entry as capacity_entry_impl
from scripts.acceptance.private_cli import installation as installation
from scripts.acceptance.private_cli.tests.ownership import _release_live_directory_tokens
from scripts.acceptance.private_cli.tests.dispatch.fixture import DispatchCase


class CapacityReceiptTests(DispatchCase):
    def test_dispatch_worker_default_override_and_independent_receipt(self):
        for supplied, chosen in ((None, 16), (2, 2), (20, 20)):
            with self.subTest(requested=supplied):
                receipt, upgrade = self.run_current_scenario(200, supplied)
                self.assertEqual(upgrade.call_count, 1)
                self.assertEqual(upgrade.call_args.args, ())
                self.assertEqual((upgrade.call_args.kwargs["parallel_tasks"],
                                  upgrade.call_args.kwargs["dispatch_workers"]), (200, chosen))
                self.assertTrue(upgrade.call_args.kwargs["response_directory"].name.endswith(".json.responses"))
                self.assertEqual(receipt["dispatch_workers"], chosen)
                self.assertEqual(receipt["concurrent_running_tasks"], 200)
                self.assertEqual(receipt["concurrent_status_bytes"], 1024 * 1024 + 1)
                self.assertEqual(receipt["capacity_proof"]["requested_task_count"], 200)
                self.assertEqual(receipt["capacity_proof"]["observed_running_task_count"], 200)
                self.assertEqual(receipt["capacity_proof"]["observed_live_lease_count"], 200)
                self.assertTrue(receipt["capacity_proof"]["queue_confirmed_while_leases_held"])
                self.assertTrue(receipt["capacity_proof"]["gate_opened_after_proof"])
                self.assertEqual(receipt["dispatch_batch"]["requested_caller_concurrency"], chosen)
                self.assertEqual(receipt["dispatch_batch"]["admitted_task_count"], 200)
                self.assertEqual(receipt["status_coalescing"], {
                    "concurrent_status_call_count": 16,
                    "pueue_status_snapshot_count": 1,
                    "shared_status_call_count": 15,
                })
                self.assertTrue(receipt["packaged_default_path"]["fresh_bootstrap"])
                self.assertEqual(receipt["result"], "PASS")
                self.assertEqual(receipt["status"], "passed")
                self.assertTrue(receipt["cleanup"]["private_root"]["verified"])

    def test_partial_failure_always_writes_sanitized_receipt(self):
        receipt, upgrade, error = self.execute_current_scenario(
            200, 8, upgrade_failure=True,
        )

        self.assertIsInstance(error, RuntimeError)
        self.assertEqual(upgrade.call_count, 1)
        self.assertEqual(receipt["result"], "FAIL")
        self.assertEqual(receipt["failure"]["phase"], "capacity_observation")
        self.assertEqual(receipt["counts"]["dispatch_completed_count"], 73)
        self.assertEqual(receipt["counts"]["admitted_task_count"], 71)
        self.assertEqual(receipt["counts"]["running_task_count"], 64)
        self.assertEqual(receipt["counts"]["live_lease_count"], 63)
        self.assertEqual(receipt["queue"], {
            "task_count": 73, "running_count": 64, "status_bytes": 4096,
        })
        self.assertEqual(receipt["cleanup"]["private_root"]["status"], "retained")
        self.assertEqual(
            set(receipt["platform"]), {"system", "kernel", "architecture"},
        )
        self.assertIn("soft_limit", receipt["file_descriptors"])
        self.assertIn("source", receipt["fingerprints"])
        serialized = json.dumps(receipt)
        self.assertNotIn("SECRET", serialized)
        self.assertNotIn("prompt credential", serialized)
        self.assertNotIn("environment", serialized)

    def test_cleanup_failure_overwrites_pending_success_with_fail_receipt(self):
        receipt, _, error = self.execute_current_scenario(
            200, 8, cleanup_failure=True,
        )

        self.assertIsInstance(error, RuntimeError)
        self.assertEqual(receipt["result"], "FAIL")
        self.assertEqual(receipt["failure"]["code"], "cleanup_failed")
        self.assertEqual(receipt["failure"]["phase"], "cleanup")
        self.assertEqual(receipt["cleanup"]["status"], "failed")
        self.assertEqual(receipt["cleanup"]["private_root"], {
            "status": "retained", "verified": True,
        })
        self.assertNotIn("SECRET cleanup diagnostic", json.dumps(receipt))

    def run_current_scenario(self, total, workers):
        receipt, upgrade, error = self.execute_current_scenario(total, workers)
        if error is not None:
            raise error
        return receipt, upgrade

    def execute_current_scenario(self, total, workers, *, upgrade_failure=False,
                                 cleanup_failure=False):
        scenario = "default" if workers is None else str(workers)
        if upgrade_failure:
            scenario += "-partial-failure"
        if cleanup_failure:
            scenario += "-cleanup-failure"
        base = Path(tempfile.mkdtemp(
            prefix=".dl-scenario-" + scenario + "-", dir=self.root,
        )).resolve(strict=True)
        output = self.root / ("receipt-" + scenario + ".json")
        _, _, old_libexec = installation.package_layout(base / "old", True)

        pending_old_layout = []

        run_json, upgrade, remove_root = _current_scenario_callbacks(base, cleanup_failure, old_libexec, pending_old_layout, self, total, upgrade_failure)
        owners = []
        real_owner = directories_operations.DirectoryOwner

        def tracked_owner(*args, **kwargs):
            owner = real_owner(*args, **kwargs)
            owners.append(owner)
            return owner

        with ExitStack() as stack:
            stack.enter_context(patch.object(sys, "argv", self.arguments(total, workers, output)))
            stack.enter_context(patch.object(tempfile, "mkdtemp",
                                            return_value=str(base)))
            stack.enter_context(patch.object(pathlib.Path, "home",
                                             return_value=self.root))
            stack.enter_context(patch.object(
                shutil, "which",
                side_effect=AssertionError("private capacity acceptance must not require Node.js"),
            ))
            stack.enter_context(patch.object(initial_impl, "run_json", side_effect=run_json))
            stack.enter_context(patch.object(
                application_impl, "DirectoryOwner", side_effect=tracked_owner,
            ))
            shutdown = stack.enter_context(patch.object(capacity_entry_impl, "shutdown_terminal_private_supervisor"))
            stack.enter_context(patch.object(finalization_impl, "shutdown_terminal_private_supervisor", shutdown))
            stack.enter_context(patch.object(
                finalization_impl, "remove_private_acceptance_root",
                side_effect=remove_root,
            ))
            stack.enter_context(patch.object(initial_impl, "assert_state_supervisor_pair", return_value=old_libexec))
            stack.enter_context(patch.object(
                initial_impl, "verify_packaged_default_path",
                return_value={"fresh_bootstrap": True, "clean_shutdown": True},
            ))
            stack.enter_context(patch.object(capacity_entry_impl, "pueue_snapshot", return_value={
                "groups": {"default": {"parallel_tasks": 0}},
            }))
            observed_upgrade = stack.enter_context(patch.object(
                capacity_entry_impl, "verify_current_installation_upgrade", side_effect=upgrade,
                autospec=True,
            ))
            stack.enter_context(redirect_stdout(io.StringIO()))
            error = None
            try:
                application_impl.main()
            except RuntimeError as raised:
                error = raised
            finally:
                for owner in reversed(owners):
                    if not getattr(owner, "_transferred", False):
                        owner.release()
                _release_live_directory_tokens(pending_old_layout)
        return json.loads(output.read_text()), observed_upgrade, error


def _current_scenario_callbacks(base, cleanup_failure, old_libexec, pending_old_layout, self, total, upgrade_failure):
    def run_json(_delegate, _env, args, **_options):
        command = args[2]
        if command == "dispatch":
            task_id = args[args.index("--id") + 1]
            task_dir = base / "state" / "tasks" / task_id
            task_dir.mkdir(parents=True)
            (task_dir / "meta.json").write_text(json.dumps({
                "client": str(old_libexec / "pueue"),
                "daemon": str(old_libexec / "pueued"),
            }))
            (task_dir / "outcome.json").write_text('{"verdict":"committed"}')
            supervisor = base / "state" / ".supervisor"
            supervisor.mkdir()
            (supervisor / "pueue.yml").write_text("fixture config\n")
            (supervisor / "daemon.identity.json").write_text(json.dumps({
                "executable": str(old_libexec / "pueued"),
                "executable_identity": "installed-path-v1",
            }))
            (base / "old-daemon-starts").write_text("started\n")
            return {"task_id": task_id, "root_id": "b" * 32,
                    "task_record": "created", "admission": "admitted"}
        if command == "status":
            return {"task_id": args[3]}
        self.assertEqual(command, "collect")
        return {"outcome": {"verdict": "committed"}}

    upgrade = _capacity_upgrade_callback(base, pending_old_layout, self, total, upgrade_failure)
    def remove_root(root_token, entries, **_kwargs):
        if cleanup_failure:
            _release_live_directory_tokens(entries)
            raise RuntimeError("SECRET cleanup diagnostic")
        self.assertEqual(
            [entry[0] for entry in _kwargs["managed_state_roots"]],
            [base / "state"],
        )
        directories_operations.rollback_owned_directories(entries)
    return run_json, upgrade, remove_root


def _capacity_upgrade_callback(base, pending_old_layout, self, total, upgrade_failure):
    def upgrade(*, release_gate, waiter_directory, client_call_log, dispatch_workers,
                old_layout_owned, evidence, run_receipt, **_kwargs):
        self.assertIsInstance(release_gate, fixture_gate.LockedReleaseGate)
        self.assertEqual(release_gate.path, base / "blocker-gate")
        self.assertGreaterEqual(release_gate.descriptor, 0, "gate opened before concurrency proof")
        self.assertEqual(waiter_directory, base / "provider-waiters")
        self.assertEqual(_kwargs["client"], installation.package_layout(base / "upgraded", True)[2] / "pueue")
        self.assertEqual(client_call_log, base / "old-client-starts-calls")
        self.assertEqual(_kwargs["upgraded_client_call_log"], base / "upgraded-client-starts-calls")
        requested_workers = dispatch_workers
        old_layout_entries = tuple(old_layout_owned)
        evidence.update({
            "capacity_proof": {
                "requested_task_count": total,
                "observed_running_task_count": total,
                "peak_observed_running_task_count": total,
                "observed_lease_candidate_count": total,
                "peak_observed_lease_candidate_count": total,
                "observed_live_lease_count": total,
                "lease_protocol": "fifo-nonce-v1",
                "lease_nonce_sha256": "a" * 64,
                "queue_confirmed_while_leases_held": True,
                "status_bytes": 1024 * 1024 + 1,
                "proof_established_before_gate": True,
                "gate_opened_after_proof": True,
            },
            "dispatch_batch": {
                "requested_caller_concurrency": requested_workers,
                "observed_peak_in_flight_dispatch_calls": min(total, requested_workers),
                "completed_dispatch_call_count": total,
                "dispatch_elapsed_seconds": 0.001,
                "admission_elapsed_seconds": 0.001,
                "admitted_task_count": total,
            },
            "status_coalescing": {
                "concurrent_status_call_count": 16,
                "pueue_status_snapshot_count": 1,
                "shared_status_call_count": 15,
            },
            "status_after_package_removal": {
                "concurrent_status_call_count": 16,
                "pueue_status_snapshot_count": 17,
            },
        })
        if upgrade_failure:
            pending_old_layout.extend(old_layout_entries)
            tracker = run_receipt
            tracker.phase("capacity_observation")
            tracker.update_counts(
                dispatch_completed_count=73,
                admitted_task_count=71,
                running_task_count=64,
                live_lease_count=63,
            )
            tracker.update_queue(
                task_count=73, running_count=64, status_bytes=4096,
            )
            raise RuntimeError("SECRET prompt credential unrestricted log")
        directories_operations.rollback_owned_directories(old_layout_entries)
        release_gate.release()
        return ["upgraded", "restarted"], 1024 * 1024 + 1
    return upgrade
