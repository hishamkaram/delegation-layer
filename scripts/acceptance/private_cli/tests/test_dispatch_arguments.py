"""Implementation methods for PrivateDispatchArgumentsTests; collected once by the acceptance package discovery."""

from contextlib import ExitStack, redirect_stderr, redirect_stdout
from copy import deepcopy
import io
import json
from pathlib import Path
from types import SimpleNamespace
import sys
import tempfile
import unittest
from unittest.mock import create_autospec, patch
import os
import pathlib
import shutil


repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.directories import operations as directories_operations
from scripts.acceptance.private_cli import configuration as private_cli_configuration
from scripts.acceptance.private_cli import errors as private_cli_errors
from scripts.acceptance.private_cli.handoff import journal as private_cli_handoff_journal
from scripts.acceptance.private_cli.handoff import policy as private_cli_handoff_policy
from scripts.acceptance.private_cli.handoff import supervisor as private_cli_handoff_supervisor
from scripts.acceptance.private_cli.handoff import workflow as private_cli_handoff_workflow
from scripts.acceptance.private_cli import leases as private_cli_leases
from scripts.acceptance.supervisor import config_policy as supervisor_config_policy

from scripts.acceptance.private_cli import application as application_impl
from scripts.acceptance.private_cli import finalization as finalization_impl
from scripts.acceptance.private_cli import scenario_entry as scenario_entry_impl
from scripts.acceptance.private_cli import initial as initial_impl
from scripts.acceptance.private_cli.capacity import entry as capacity_entry_impl
from scripts.acceptance.private_cli import installation as installation
from scripts.acceptance.private_cli.handoff import cleanup as handoff_cleanup_impl
from scripts.acceptance.processes import operations as process_owner_impl

from scripts.acceptance.testing.resources import DirectoryPinOwner
from scripts.acceptance.private_cli.tests.fixtures import _release_live_directory_tokens
from scripts.acceptance.private_cli.tests.fixtures import materialize_candidate_pair
from scripts.acceptance.private_cli.tests.fixtures import materialize_supervisor_pair


class PrivateDispatchArgumentsTests(unittest.TestCase):
    def test_handoff_task_binding_accepts_exact_packaged_supervisor(self):
        binding = {
            "config_path": "/state/.supervisor/pueue.yml",
            "client_executable": "/package/libexec/pueue",
            "client_sha256": "a" * 64,
            "daemon_executable": "/package/libexec/pueued",
            "daemon_sha256": "b" * 64,
        }
        private_cli_handoff_policy.require_handoff_task_binding(
            json.dumps({"supervisor_config": binding}).encode(), binding,
        )

    def test_handoff_task_binding_rejects_drift_and_unrelated_path_text(self):
        binding = {
            "config_path": "/state/.supervisor/pueue.yml",
            "client_executable": "/package/libexec/pueue",
            "client_sha256": "a" * 64,
            "daemon_executable": "/package/libexec/pueued",
            "daemon_sha256": "b" * 64,
        }
        for key in binding:
            with self.subTest(changed=key):
                changed = {**binding, key: "different"}
                metadata = {"supervisor_config": changed, "unrelated": binding}
                with self.assertRaisesRegex(RuntimeError, "inspection journal supervisor"):
                    private_cli_handoff_policy.require_handoff_task_binding(json.dumps(metadata).encode(), binding)
        for metadata in ({}, [], {"supervisor_config": None}):
            with self.subTest(invalid=metadata):
                with self.assertRaises(RuntimeError):
                    private_cli_handoff_policy.require_handoff_task_binding(json.dumps(metadata).encode(), binding)

    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="delegate-dispatch-args-")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name).resolve(strict=True)
        self.external_task_id = "b" * 32
        self.private_task_id = "c" * 32
        self.enterContext(patch.object(installation, "build_candidate_pair", side_effect=materialize_candidate_pair))
        self.enterContext(patch.object(installation, "install_supervisor_pair", side_effect=materialize_supervisor_pair))
        self.sources = {}
        for name in ("delegate", "runner", "pueue", "pueued"):
            source = self.root / name
            source.write_text("#!/bin/sh\nexit 0\n")
            source.chmod(0o700)
            self.sources[name] = source

    def handoff_journal(self):
        journal = self.root / "inspection-group"
        journal.mkdir()
        private_config = self.root / ".supervisor" / "pueue.yml"
        root_id = "a" * 32
        legacy = {"root_id": root_id, "supervisor": {"config_path": "/external/pueue.yml"}}
        successor = {"root_id": root_id, "supervisor": {"config_path": str(private_config)}}
        (journal / "request.json").write_text(json.dumps(legacy))
        (journal / "migration-complete.json").write_text(json.dumps({"successor": successor}))
        status = {
            "command": "supervisor", "root_id": root_id,
            "supervisor_control": {
                "action": "status", "state": "migrated",
                "migration_phase": "complete", "next_action": "wait_for_legacy_work",
                "migration_readiness": "blocked", "active_work": "none",
                "first_blocker": {
                    "kind": "task", "task_id": self.external_task_id,
                    "reason_code": "owner_busy", "next_action": "wait_for_legacy_work",
                },
            },
        }
        return private_config, status

    def test_handoff_journal_uses_canonical_status_without_materialized_generation(self):
        private_config, status = self.handoff_journal()
        self.assertEqual(list(self.root.glob("inspection-group-*")), [])
        for state, phase in (("migrated", "complete"), ("ready", "adopted")):
            with self.subTest(state=state, phase=phase):
                observed = {
                    **status,
                    "supervisor_control": {
                        **status["supervisor_control"], "state": state, "migration_phase": phase,
                    },
                }
                evidence = private_cli_handoff_journal.read_external_inspection_handoff_journal(
                    self.root, private_config, supervisor_status=observed,
                    expected_external_task_id=self.external_task_id,
                )
                self.assertEqual(evidence["successor"]["supervisor"]["config_path"], str(private_config))
                self.assertEqual(evidence["canonical_status"], observed["supervisor_control"])

    def private_handoff_status(self, status, queue_state="queued"):
        observed = deepcopy(status)
        observed["supervisor_control"].update({
            "active_work": "present", "next_action": "wait_for_legacy_work",
            "first_blocker": {
                "kind": "queue", "task_id": self.private_task_id, "queue_state": queue_state,
                "reason_code": "queue_work_present", "next_action": "wait_for_legacy_work",
            },
        })
        return observed

    def test_handoff_journal_accepts_completed_routing_with_exact_live_external_task(self):
        private_config, status = self.handoff_journal()
        status.update({"failure": None, "error": None})
        before = deepcopy(status)
        evidence = private_cli_handoff_journal.read_external_inspection_handoff_journal(
            self.root, private_config, supervisor_status=status,
            expected_external_task_id=self.external_task_id,
        )
        self.assertEqual(evidence["canonical_status"], status["supervisor_control"])
        self.assertEqual(evidence["successor"]["supervisor"]["config_path"], str(private_config))
        self.assertEqual(status, before)

    def test_handoff_journal_accepts_only_known_active_private_queue_states(self):
        private_config, status = self.handoff_journal()
        for queue_state in ("queued", "stashed", "running"):
            with self.subTest(queue_state=queue_state):
                observed = self.private_handoff_status(status, queue_state)
                evidence = private_cli_handoff_journal.read_external_inspection_handoff_journal(
                    self.root, private_config, supervisor_status=observed,
                    expected_external_task_id=self.external_task_id,
                    expected_private_task_id=self.private_task_id,
                )
                self.assertEqual(evidence["canonical_status"], observed["supervisor_control"])

    def test_live_external_owner_rejects_old_generic_closure_reason_and_wrong_actions(self):
        private_config, status = self.handoff_journal()
        for reason, action in (
                ("runtime_closure_unproven", "human_review_task"),
                ("runtime_closure_unproven", "wait_for_legacy_work"),
                ("owner_busy", "human_review_task"),
                ("owner_busy", "cancel_task"),
                ("owner_busy", "stop_and_report")):
            observed = deepcopy(status)
            observed["supervisor_control"]["next_action"] = action
            observed["supervisor_control"]["first_blocker"].update(reason_code=reason, next_action=action)
            before = deepcopy(observed)
            with self.subTest(reason=reason, action=action), self.assertRaisesRegex(RuntimeError, "handoff maintenance"):
                private_cli_handoff_journal.read_external_inspection_handoff_journal(
                    self.root, private_config, supervisor_status=observed,
                    expected_external_task_id=self.external_task_id,
                )
            self.assertEqual(observed, before)

    def test_handoff_journal_rejects_wrong_or_missing_maintenance_projection(self):
        private_config, status = self.handoff_journal()
        for private in (False, True):
            valid = self.private_handoff_status(status) if private else status
            invalid_projections = []
            for field, values in {
                "migration_readiness": (None, "clear", "unknown", "fault"),
                "active_work": (None, "unknown", "none" if private else "present"),
                "next_action": (None, "none", "stop_and_report", "run_supervisor_migrate"),
                "first_blocker": (None, [], {}, "task"),
            }.items():
                for value in values:
                    changed = deepcopy(valid)
                    changed["supervisor_control"][field] = value
                    invalid_projections.append(changed)
                missing = deepcopy(valid)
                del missing["supervisor_control"][field]
                invalid_projections.append(missing)
            for field, values in {
                "kind": ("inspection", "task" if private else "queue"),
                "task_id": ("d" * 32, self.external_task_id if private else self.private_task_id, None, []),
                "reason_code": (None, "maintenance_evidence_fault", "runtime_evidence_unreadable",
                                "observation_deadline_exceeded",
                                "runtime_closure_unproven" if private else "queue_work_present"),
                "next_action": (None, "none", "stop_and_report", "human_review_task"),
            }.items():
                for value in values:
                    changed = deepcopy(valid)
                    changed["supervisor_control"]["first_blocker"][field] = value
                    invalid_projections.append(changed)
                missing = deepcopy(valid)
                del missing["supervisor_control"]["first_blocker"][field]
                invalid_projections.append(missing)
            for value in (None, "d" * 32):
                changed = deepcopy(valid)
                changed["supervisor_control"]["first_blocker"]["operation_id"] = value
                invalid_projections.append(changed)
            if not private:
                changed = deepcopy(valid)
                changed["supervisor_control"]["first_blocker"]["queue_state"] = "running"
                invalid_projections.append(changed)
            for observed in invalid_projections:
                with self.subTest(private=private, observed=observed):
                    with self.assertRaisesRegex(RuntimeError, "handoff maintenance"):
                        private_cli_handoff_journal.read_external_inspection_handoff_journal(
                            self.root, private_config, supervisor_status=observed,
                            expected_external_task_id=self.external_task_id,
                            expected_private_task_id=self.private_task_id if private else None,
                        )

    def test_handoff_journal_rejects_inactive_or_malformed_private_queue_state(self):
        private_config, status = self.handoff_journal()
        for queue_state in (None, "ended", "unknown", "Running", "Queued", "Stashed", "", [], {}):
            with self.subTest(queue_state=queue_state):
                with self.assertRaisesRegex(RuntimeError, "private queue state is not active"):
                    private_cli_handoff_journal.read_external_inspection_handoff_journal(
                        self.root, private_config, supervisor_status=self.private_handoff_status(status, queue_state),
                        expected_external_task_id=self.external_task_id,
                        expected_private_task_id=self.private_task_id,
                    )
        missing = self.private_handoff_status(status)
        del missing["supervisor_control"]["first_blocker"]["queue_state"]
        with self.assertRaisesRegex(RuntimeError, "private queue state is not active"):
            private_cli_handoff_journal.read_external_inspection_handoff_journal(
                self.root, private_config, supervisor_status=missing,
                expected_external_task_id=self.external_task_id, expected_private_task_id=self.private_task_id,
            )

    def test_handoff_journal_rejects_a_blocker_from_the_wrong_fixture_case(self):
        private_config, status = self.handoff_journal()
        for observed, expected_private in ((status, self.private_task_id), (self.private_handoff_status(status), None)):
            with self.subTest(expected_private=expected_private):
                with self.assertRaisesRegex(RuntimeError, "handoff maintenance|private queue state is not active"):
                    private_cli_handoff_journal.read_external_inspection_handoff_journal(
                        self.root, private_config, supervisor_status=observed,
                        expected_external_task_id=self.external_task_id, expected_private_task_id=expected_private,
                    )

    def test_handoff_journal_rejects_invalid_expected_task_identities(self):
        private_config, status = self.handoff_journal()
        for field in ("expected_external_task_id", "expected_private_task_id"):
            invalid_ids = ["", "b" * 31, "b" * 33, "B" * 32, "z" * 32, [], {}, 1]
            invalid_ids.append(None if field == "expected_external_task_id" else self.external_task_id)
            for invalid_id in invalid_ids:
                with self.subTest(field=field, invalid_id=invalid_id):
                    identities = {"expected_external_task_id": self.external_task_id}
                    identities[field] = invalid_id
                    # Dispatch responses are decoded JSON; malformed values must fail this boundary too.
                    decoded_identities = json.loads(json.dumps(identities))
                    with self.assertRaisesRegex(RuntimeError, "expected .* task identity is invalid"):
                        private_cli_handoff_journal.read_external_inspection_handoff_journal(
                            self.root, private_config, supervisor_status=status, **decoded_identities,
                        )

    def test_handoff_journal_rejects_incomplete_or_unrelated_canonical_status(self):
        private_config, status = self.handoff_journal()
        invalid_statuses = [
            None, {}, [], {**status, "root_id": "d" * 32}, {**status, "command": "models"},
            {**status, "failure": {"code": "evidence_fault"}}, {**status, "error": "unavailable"},
        ]
        for field in ("failure", "error"):
            for value in ({}, [], "", 0, False):
                invalid_statuses.append({**status, field: value})
        for field, value in (
                ("action", "migrate"), ("state", "external"),
                ("migration_phase", "pending"), ("state", "ready"), ("migration_phase", "adopted"),
                ("next_action", "run_supervisor_migrate"), ("supervisor_control", None)):
            if field == "supervisor_control":
                invalid_statuses.append({**status, field: value})
                continue
            invalid_statuses.append({
                **status, "supervisor_control": {**status["supervisor_control"], field: value},
            })
        for invalid in invalid_statuses:
            with self.subTest(status=invalid):
                with self.assertRaisesRegex(RuntimeError, "canonical supervisor status|CLI did not validate|handoff maintenance"):
                    private_cli_handoff_journal.read_external_inspection_handoff_journal(
                        self.root, private_config, supervisor_status=invalid,
                        expected_external_task_id=self.external_task_id,
                    )
        (self.root / "inspection-group" / "migration-complete.json").unlink()
        with self.assertRaisesRegex(RuntimeError, "completion marker is missing"):
            private_cli_handoff_journal.read_external_inspection_handoff_journal(
                self.root, private_config, supervisor_status=status,
                expected_external_task_id=self.external_task_id,
            )

    def test_handoff_journal_rejects_invalid_records_and_successor_binding(self):
        private_config, status = self.handoff_journal()
        journal = self.root / "inspection-group"
        request_path = journal / "request.json"
        migration_path = journal / "migration-complete.json"
        request = json.loads(request_path.read_text())
        migration = json.loads(migration_path.read_text())
        faults = (
            (request_path, [], "journal request is invalid"),
            (migration_path, [], "completion marker is invalid"),
            (migration_path, {}, "omitted its successor"),
            (migration_path, {"successor": []}, "omitted its successor"),
            (request_path, {**request, "supervisor": None}, "omitted supervisor bindings"),
            (migration_path, {"successor": {"supervisor": None}}, "omitted supervisor bindings"),
            (request_path, {**request, "supervisor": {"config_path": str(private_config)}}, "already private"),
            (migration_path, {"successor": {"supervisor": {"config_path": "/unrelated/pueue.yml"}}},
             "not the private state-root supervisor"),
        )
        for path, value, message in faults:
            with self.subTest(record=path.name, value=value):
                request_path.write_text(json.dumps(request))
                migration_path.write_text(json.dumps(migration))
                path.write_text(json.dumps(value))
                with self.assertRaisesRegex(RuntimeError, message):
                    private_cli_handoff_journal.read_external_inspection_handoff_journal(
                        self.root, private_config, supervisor_status=status,
                        expected_external_task_id=self.external_task_id,
                    )
        for path, message in ((request_path, "journal request is missing"),
                              (migration_path, "completion marker is missing")):
            original = json.dumps(request if path == request_path else migration)
            for symlink in (False, True):
                with self.subTest(record=path.name, symlink=symlink):
                    request_path.write_text(json.dumps(request))
                    migration_path.write_text(json.dumps(migration))
                    path.unlink()
                    if symlink:
                        target = self.root / (path.name + ".target")
                        target.write_text(original)
                        path.symlink_to(target)
                    with self.assertRaisesRegex(RuntimeError, message):
                        private_cli_handoff_journal.read_external_inspection_handoff_journal(
                            self.root, private_config, supervisor_status=status,
                            expected_external_task_id=self.external_task_id,
                        )
                    if symlink:
                        path.unlink()
                    path.write_text(original)

    def test_handoff_workflow_passes_dispatch_owned_task_identities(self):
        task = SimpleNamespace(
            task_id=self.external_task_id, snapshot_name="before.json", wrapper_calls=[], label="external", row={},
        )
        case = create_autospec(private_cli_handoff_workflow.HandoffCase, instance=True)
        case.state = self.root
        case.client = self.root
        for response in (None, {"task_id": self.private_task_id}):
            with self.subTest(automatic_dispatch=response is not None):
                with patch.object(private_cli_handoff_workflow, "_initialize_handoff_case",
                                  return_value=(None, None, {}, lambda: None)), \
                        patch.object(private_cli_handoff_workflow, "_start_external_task", return_value=(task, 1)), \
                        patch.object(private_cli_handoff_workflow, "_trigger_private_handoff", return_value=response), \
                        patch.object(private_cli_handoff_workflow, "_observe_handoff_transition") as observe, \
                        patch.object(private_cli_handoff_workflow, "assert_state_supervisor_pair",
                                     side_effect=RuntimeError("transition observed")), \
                        patch.object(private_cli_handoff_workflow, "_finalize_handoff_case"):
                    with self.assertRaisesRegex(RuntimeError, "transition observed"):
                        private_cli_handoff_workflow._run_handoff_case(case)
                self.assertEqual(observe.call_args.kwargs["expected_external_task_id"], self.external_task_id)
                self.assertEqual(observe.call_args.kwargs["expected_private_task_id"],
                                 self.private_task_id if response is not None else None)

    def arguments(self, total, workers, output=None, scenario="capacity"):
        output = output or (self.root / "receipt.json")
        args = ["acceptance/private_cli/cli.py"]
        for name in ("pueue", "pueued"):
            args.extend(["--" + name, str(self.sources[name])])
        args.extend(["--output", str(output), "--parallel-tasks", str(total)])
        if scenario != private_cli_configuration.EXTERNAL_INSPECTION_HANDOFF_SCENARIO:
            args.append("--runtime-only")
        if scenario != "capacity":
            args.extend(["--scenario", scenario])
        if workers is not None:
            args.extend(["--dispatch-workers", str(workers)])
        return args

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

    def test_non_capacity_task_count_is_rejected_before_fixture_setup(self):
        for total in (0, 1, 199, 201):
            with self.subTest(total=total):
                errors = io.StringIO()
                with patch.object(sys, "argv", self.arguments(total, 8)), \
                        patch.object(tempfile, "mkdtemp") as setup, \
                        redirect_stderr(errors):
                    with self.assertRaises(SystemExit) as raised:
                        application_impl.main()
                self.assertEqual(raised.exception.code, 2)
                self.assertIn("must be exactly 200", errors.getvalue())
                setup.assert_not_called()

    def test_default_stop_requires_exact_three_tasks_before_fixture_setup(self):
        for total in (0, 1, 2, 200):
            with self.subTest(total=total):
                errors = io.StringIO()
                with patch.object(
                        sys, "argv",
                        self.arguments(total, 2, scenario=private_cli_configuration.DEFAULT_STOP_SCENARIO)), \
                        patch.object(tempfile, "mkdtemp") as setup, \
                        redirect_stderr(errors):
                    with self.assertRaises(SystemExit) as raised:
                        application_impl.main()
                self.assertEqual(raised.exception.code, 2)
                self.assertIn("must be exactly 3", errors.getvalue())
                setup.assert_not_called()

    def test_external_handoff_requires_exact_two_tasks_before_fixture_setup(self):
        for total in (0, 1, 3, 200):
            with self.subTest(total=total):
                errors = io.StringIO()
                with patch.object(
                        sys, "argv",
                        self.arguments(
                            total, 2,
                            scenario=private_cli_configuration.EXTERNAL_INSPECTION_HANDOFF_SCENARIO,
                        )), \
                        patch.object(tempfile, "mkdtemp") as setup, \
                        redirect_stderr(errors):
                    with self.assertRaises(SystemExit) as raised:
                        application_impl.main()
                self.assertEqual(raised.exception.code, 2)
                self.assertIn("must be exactly 2", errors.getvalue())
                setup.assert_not_called()

    def test_external_handoff_rejects_runtime_only_before_fixture_setup(self):
        arguments = self.arguments(
            2, 2, scenario=private_cli_configuration.EXTERNAL_INSPECTION_HANDOFF_SCENARIO,
        ) + ["--runtime-only"]
        errors = io.StringIO()
        with patch.object(sys, "argv", arguments), \
                patch.object(tempfile, "mkdtemp") as setup, \
                redirect_stderr(errors):
            with self.assertRaises(SystemExit) as raised:
                application_impl.main()
        self.assertEqual(raised.exception.code, 2)
        self.assertIn("cannot be runtime-only", errors.getvalue())
        setup.assert_not_called()

    def test_external_supervisor_start_has_configured_parent_directories(self):
        owner = directories_operations.DirectoryOwner()
        started = []
        self.addCleanup(owner.rollback)

        for case_label in ("explicit-migrate", "automatic-models", "automatic-dispatch"):
            with self.subTest(case=case_label):
                case_root = owner.create(
                    "external handoff case " + case_label,
                    self.root / ("case-" + case_label), self.root,
                )
                external_root = owner.create(
                    "external supervisor " + case_label,
                    case_root.directory / "external-supervisor", case_root.directory,
                )
                handoff_cleanup_impl.prepare_external_supervisor_directories(
                    owner, external_root, case_label,
                )
                config = supervisor_config_policy.config_for(external_root.directory)
                configured = config["shared"]
                required_directories = tuple(
                    Path(configured[name])
                    for name in ("pueue_directory", "runtime_directory")
                )

                process_root = owner.create(
                    "external supervisor process capture " + case_label,
                    case_root.directory / "external-supervisor-processes", case_root.directory,
                )
                processes = process_owner_impl.Processes(
                    process_root.directory, environment={}, capture_root=process_root,
                    return_result=True,
                )
                test_case = self

                class FakePopen:
                    def __init__(self, argv, **_kwargs):
                        self.pid = 8000 + len(started)
                        self.returncode = 0
                        self.asserted_argv = tuple(argv)
                        test_case.assertTrue(all(path.is_dir() for path in required_directories))
                        started.append(case_label)

                    @staticmethod
                    def poll():
                        return 0

                    @staticmethod
                    def wait():
                        return 0

                with patch.object(process_owner_impl.subprocess, "Popen", FakePopen):
                    process = processes.start(
                        "external-daemon",
                        [str(self.sources["pueued"]), "-c",
                         str(external_root.directory / "pueue.yml")],
                        external_root.directory,
                    )
                    result = process.wait(timeout=1, expected=0)
                self.assertEqual(result["exit_code"], 0)

        self.assertEqual(started, [
            "explicit-migrate", "automatic-models", "automatic-dispatch",
        ])

    def test_external_handoff_success_writes_pass_receipt(self):
        receipt, error = self.execute_external_handoff_scenario()
        self.assertIsNone(error)
        self.assertEqual(receipt["result"], "PASS")
        self.assertEqual(receipt["status"], "passed")
        self.assertEqual(receipt["scenario"], private_cli_configuration.EXTERNAL_INSPECTION_HANDOFF_SCENARIO)
        cases = receipt["external_inspection_handoff"]
        self.assertEqual(set(cases), {
            "explicit-migrate", "automatic-models", "automatic-dispatch",
        })
        for label, case in cases.items():
            self.assertEqual(case["case"], label)
            self.assertEqual(case["handoff_action"], label)
            self.assertEqual(case["cleanup"], {
                "fixture_waiter_entries": "pending",
                "lifetime_closure": "canonical-managed-validator",
                "external_daemon": "pending",
                "private_daemon": "pending",
            })
        self.assertEqual(receipt["external_inspection_handoff_case_count"], 3)

    def test_external_handoff_closure_failure_writes_fail_receipt(self):
        receipt, error = self.execute_external_handoff_scenario(
            failure=RuntimeError("managed lifetime closure failed"),
        )
        self.assertIsInstance(error, RuntimeError)
        self.assertEqual(receipt["result"], "FAIL")
        self.assertEqual(receipt["status"], "failed")
        self.assertEqual(receipt["failure"]["phase"], "external_inspection_explicit_migrate")
        self.assertEqual(receipt["cleanup"]["private_root"]["status"], "retained")

    def test_external_handoff_closure_requires_empty_scope(self):
        closure = {
            "intent": {"deadline": "2030-01-01T00:00:00Z", "created_at": "2029-01-01T00:00:00Z"},
            "registration": {
                "created_at": "2029-01-01T00:00:01Z",
                "scope_kind": "process-group",
                "assurance": "fixture",
            },
            "worker_wait": {"child_pid": 123, "result": "exited", "exit_code": 0},
            "termination": {"cause": "completed", "scope_empty": True},
            "launches": [{"pid": 123}],
        }
        evidence = private_cli_handoff_policy.external_handoff_closure_evidence(closure, "a" * 32)
        self.assertEqual(evidence["termination"]["scope_empty"], True)
        self.assertEqual(evidence["launch_count"], 1)
        invalid = dict(closure)
        invalid["termination"] = {"cause": "completed", "scope_empty": False}
        with self.assertRaises(RuntimeError):
            private_cli_handoff_policy.external_handoff_closure_evidence(invalid, "a" * 32)

    def test_post_start_receipt_failure_retains_canonical_process_registry_entry(self):
        registered = []

        class FakeProcess:
            def __init__(self, directory, argv, _cwd, _environment, _capture_root, **kwargs):
                self.pid = 7101
                self.argv = [str(argument) for argument in argv]
                self.directory = directory
                self.result = None
                registered.append(self)
                kwargs["on_started"](self)

            def poll(self):
                return None

        with tempfile.TemporaryDirectory(prefix="delegate-start-receipt-") as directory:
            root = Path(directory)
            owner = directories_operations.DirectoryOwner()
            capture_root = owner.create("capture root", root / "capture", root)
            try:
                processes = process_owner_impl.Processes(
                    capture_root.directory, environment={}, capture_root=capture_root,
                )
                with patch.object(process_owner_impl, "Process", FakeProcess), \
                        patch.object(process_owner_impl, "write_json", side_effect=OSError("receipt unavailable")):
                    with self.assertRaisesRegex(OSError, "receipt unavailable"):
                        processes.start(
                            "external-daemon", ["/fixture/pueued", "-c", "/fixture/pueue.yml"],
                            root,
                        )

                self.assertEqual(len(registered), 1)
                self.assertIs(private_cli_handoff_supervisor.registered_process_handle(processes), registered[0])
                self.assertEqual(processes.pending(), [{
                    "pid": 7101,
                    "argv": ["/fixture/pueued", "-c", "/fixture/pueue.yml"],
                    "directory": str(capture_root.directory / "001-external-daemon"),
                }])
            finally:
                owner.rollback()

    def test_failed_lifetime_closure_retains_fixture_fifos(self):
        class Cohort:
            def __init__(self):
                self.removed = 0
                self.closed = 0

            def remove_closed_fifos(self):
                self.removed += 1

            def close(self):
                self.closed += 1

        cohort = Cohort()
        evidence = {"cleanup": {"fixture_waiter_entries": "pending"}}
        cleanup_errors = []
        with patch.object(
                handoff_cleanup_impl, "await_managed_lifetime_closure",
                side_effect=RuntimeError("closure is not proven")):
            closure_proven = handoff_cleanup_impl.cleanup_external_handoff_cohorts(
                Path("/fixture/state"), ("a" * 32,), Path("/fixture/waiters"),
                (cohort,), evidence, cleanup_errors,
            )

        self.assertFalse(closure_proven)
        self.assertEqual(cohort.removed, 0)
        self.assertEqual(cohort.closed, 1)
        self.assertEqual(evidence["cleanup"]["fixture_waiter_entries"],
                         "retained-unproven-closure")
        self.assertEqual(cleanup_errors, ["managed lifetime closure failed: closure is not proven"])

    def test_admitted_task_before_cohort_acquisition_retains_unproven_work(self):
        evidence = {"cleanup": {"fixture_waiter_entries": "pending"}}
        cleanup_errors = []
        state = Path("/fixture/state")
        task_ids = ("a" * 32,)
        with patch.object(
                handoff_cleanup_impl, "await_managed_lifetime_closure",
                side_effect=RuntimeError("task closure is not proven")) as await_closure, \
                patch.object(handoff_cleanup_impl, "require_empty_fixture_waiters") as empty:
            closure_proven = handoff_cleanup_impl.cleanup_external_handoff_cohorts(
                state, task_ids, Path("/fixture/waiters"), (None, None),
                evidence, cleanup_errors,
            )

        self.assertFalse(closure_proven)
        await_closure.assert_called_once_with(state, task_ids, timeout=45)
        empty.assert_not_called()
        self.assertEqual(evidence["cleanup"]["fixture_waiter_entries"],
                         "retained-unproven-closure")
        self.assertEqual(cleanup_errors, ["managed lifetime closure failed: task closure is not proven"])

    def test_post_start_failure_without_created_work_checks_empty_waiters(self):
        evidence = {"cleanup": {"fixture_waiter_entries": "pending"}}
        cleanup_errors = []
        with patch.object(handoff_cleanup_impl, "await_managed_lifetime_closure") as await_closure, \
                patch.object(handoff_cleanup_impl, "require_empty_fixture_waiters") as empty:
            closure_proven = handoff_cleanup_impl.cleanup_external_handoff_cohorts(
                Path("/fixture/state"), (), Path("/fixture/waiters"), (None, None),
                evidence, cleanup_errors,
            )

        self.assertTrue(closure_proven)
        await_closure.assert_not_called()
        empty.assert_called_once_with(Path("/fixture/waiters"))
        self.assertEqual(cleanup_errors, [])

    def test_started_inspection_without_task_id_requires_lifetime_closure(self):
        evidence = {"cleanup": {"fixture_waiter_entries": "pending"}}
        cleanup_errors = []
        state = Path("/fixture/state")
        with patch.object(
                handoff_cleanup_impl, "await_managed_lifetime_closure",
                side_effect=RuntimeError("inspection closure is not proven"),
        ) as await_closure, patch.object(
                handoff_cleanup_impl, "require_empty_fixture_waiters",
        ) as empty:
            closure_proven = handoff_cleanup_impl.cleanup_external_handoff_cohorts(
                state, (), Path("/fixture/waiters"), (None, None), evidence,
                cleanup_errors, delegate_control_started=True,
            )

        self.assertFalse(closure_proven)
        await_closure.assert_called_once_with(state, (), timeout=45)
        empty.assert_not_called()
        self.assertEqual(evidence["cleanup"]["fixture_waiter_entries"],
                         "retained-unproven-closure")
        self.assertEqual(
            cleanup_errors,
            ["managed lifetime closure failed: inspection closure is not proven"],
        )

    def test_successful_lifetime_closure_removes_fixture_fifos(self):
        class Cohort:
            def __init__(self):
                self.removed = 0
                self.closed = 0

            def remove_closed_fifos(self):
                self.removed += 1

            def close(self):
                self.closed += 1

        cohort = Cohort()
        evidence = {"cleanup": {"fixture_waiter_entries": "pending"}}
        cleanup_errors = []
        with patch.object(handoff_cleanup_impl, "await_managed_lifetime_closure", return_value={}), \
                patch.object(handoff_cleanup_impl, "require_empty_fixture_waiters") as empty:
            closure_proven = handoff_cleanup_impl.cleanup_external_handoff_cohorts(
                Path("/fixture/state"), ("a" * 32,), Path("/fixture/waiters"),
                (cohort,), evidence, cleanup_errors,
            )

        self.assertTrue(closure_proven)
        self.assertEqual(cohort.removed, 1)
        self.assertEqual(cohort.closed, 1)
        empty.assert_called_once_with(Path("/fixture/waiters"))
        self.assertEqual(cleanup_errors, [])

    def execute_external_handoff_scenario(self, failure=None, failure_case=None,
                                          return_cleanup=False):
        base = Path(tempfile.mkdtemp(prefix=".dl-external-handoff-", dir=self.root)).resolve(strict=True)
        output_name = "failure" if failure else "success"
        if failure_case is not None:
            output_name += "-" + failure_case
        output = self.root / ("external-handoff-%s.json" % output_name)
        owners = []
        closure_calls = []
        shutdown_calls = []
        def tracked_owner():
            owner = DirectoryPinOwner(self)
            owners.append(owner)
            return owner

        run_handoff = _external_handoff_callback(failure, failure_case)
        def remove_root(_root_token, entries, **_kwargs):
            directories_operations.rollback_owned_directories(entries)

        def record_closure(state, task_ids, **_kwargs):
            closure_calls.append((state, tuple(task_ids)))
            return {}

        def record_shutdown(_delegate, client, config, _env, *, state, task_ids, **_kwargs):
            shutdown_calls.append((client, config, state, tuple(task_ids)))

        arguments = self.arguments(
            2, 2, output, scenario=private_cli_configuration.EXTERNAL_INSPECTION_HANDOFF_SCENARIO,
        )
        with ExitStack() as stack:
            stack.enter_context(patch.object(sys, "argv", arguments))
            stack.enter_context(patch.object(tempfile, "mkdtemp",
                                             return_value=str(base)))
            stack.enter_context(patch.object(pathlib.Path, "home",
                                             return_value=self.root))
            stack.enter_context(patch.object(application_impl, "DirectoryOwner",
                                             side_effect=tracked_owner))
            stack.enter_context(patch.object(
                scenario_entry_impl, "run_external_inspection_handoff_acceptance",
                side_effect=run_handoff, autospec=True,
            ))
            stack.enter_context(patch.object(
                finalization_impl, "remove_private_acceptance_root", side_effect=remove_root,
            ))
            stack.enter_context(patch.object(
                finalization_impl, "await_managed_lifetime_closure_until", side_effect=record_closure,
            ))
            stack.enter_context(patch.object(
                finalization_impl, "shutdown_terminal_private_supervisor", side_effect=record_shutdown,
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
        result = (json.loads(output.read_text()), error)
        if return_cleanup:
            return (*result, closure_calls, shutdown_calls)
        return result

    def test_later_case_failure_binds_cleanup_to_each_current_case(self):
        for failure_case in ("automatic-models", "automatic-dispatch"):
            with self.subTest(failure_case=failure_case):
                receipt, error, closure_calls, shutdown_calls = self.execute_external_handoff_scenario(
                    failure=RuntimeError("case failed"), failure_case=failure_case,
                    return_cleanup=True,
                )
                self.assertIsInstance(error, RuntimeError)
                self.assertEqual(receipt["result"], "FAIL")
                self.assertEqual(len(closure_calls), 1)
                self.assertEqual(len(shutdown_calls), 1)
                closure_state, closure_task_ids = closure_calls[0]
                shutdown_client, shutdown_config, shutdown_state, shutdown_task_ids = shutdown_calls[0]
                self.assertEqual(closure_state, shutdown_state)
                self.assertEqual(closure_task_ids, shutdown_task_ids)
                self.assertEqual(closure_state.name, "state")
                self.assertEqual(closure_state.parent.name, "external-handoff-" + failure_case)
                self.assertEqual(closure_task_ids, (
                    failure_case + "-task-a", failure_case + "-task-b",
                ))
                self.assertEqual(shutdown_config, closure_state / ".supervisor" / "pueue.yml")
                self.assertEqual(shutdown_client.name, "pueue")

    def test_invalid_workers_are_rejected_before_fixture_setup(self):
        for workers in (0, -1, "1.5", "not-an-integer"):
            with self.subTest(workers=workers):
                errors = io.StringIO()
                with patch.object(sys, "argv", self.arguments(200, workers)), \
                        patch.object(tempfile, "mkdtemp") as setup, \
                        redirect_stderr(errors):
                    with self.assertRaises(SystemExit) as raised:
                        application_impl.main()
                self.assertEqual(raised.exception.code, 2)
                self.assertIn("--dispatch-workers", errors.getvalue())
                setup.assert_not_called()

    def test_missing_shutdown_probe_is_rejected_before_fixture_setup(self):
        output = self.root / "receipt.json"
        with patch.object(sys, "argv", self.arguments(200, 8, output)), \
                patch.object(os, "access", return_value=False), \
                patch.object(tempfile, "mkdtemp") as setup:
            with self.assertRaises(private_cli_errors.AcceptanceBlocked):
                application_impl.main()
        setup.assert_not_called()
        receipt = json.loads(output.read_text())
        self.assertEqual(receipt["result"], "BLOCKED")
        self.assertEqual(receipt["failure"]["code"], "shutdown-probe-unavailable")
        self.assertEqual(receipt["counts"]["admitted_task_count"], 0)

    def test_existing_output_is_rejected_before_fixture_setup(self):
        for destination in ("receipt.json", "receipt.json.responses"):
            with self.subTest(destination=destination):
                output = self.root / "receipt.json"
                output.unlink(missing_ok=True)
                response_directory = self.root / "receipt.json.responses"
                if response_directory.exists():
                    response_directory.rmdir()
                occupied = self.root / destination
                if occupied.suffix == ".responses":
                    occupied.mkdir()
                else:
                    occupied.write_text("old receipt\n")
                with patch.object(sys, "argv", self.arguments(200, 8, output)), \
                        patch.object(tempfile, "mkdtemp") as setup:
                    with self.assertRaisesRegex(RuntimeError, "already exists"):
                        application_impl.main()
                setup.assert_not_called()
                if occupied.is_dir():
                    occupied.rmdir()
                else:
                    occupied.unlink()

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


def _external_handoff_callback(failure, failure_case):
    def run_handoff(*, private_config, attempted_task_ids, case_label, handoff_action, **_kwargs):
        private_config.parent.mkdir(parents=True, exist_ok=True)
        private_config.write_text("fixture private config\n")
        attempted_task_ids.extend([case_label + "-task-a", case_label + "-task-b"])
        if failure is not None and (failure_case is None or case_label == failure_case):
            raise failure
        return {
            "scenario": private_cli_configuration.EXTERNAL_INSPECTION_HANDOFF_SCENARIO,
            "case": case_label,
            "handoff_action": handoff_action,
            "cleanup": {
                "fixture_waiter_entries": "pending",
                "lifetime_closure": "canonical-managed-validator",
                "external_daemon": "pending",
                "private_daemon": "pending",
            },
        }
    return run_handoff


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
        self.assertIsInstance(release_gate, private_cli_leases.LockedReleaseGate)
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
