"""Lifetime closure, waiter retention and process accounting."""

from pathlib import Path
import tempfile
from unittest.mock import patch
from scripts.acceptance.directories import operations as directories_operations
from scripts.acceptance.private_cli.handoff import policy as private_cli_handoff_policy
from scripts.acceptance.private_cli.handoff import supervisor as private_cli_handoff_supervisor
from scripts.acceptance.private_cli.handoff import cleanup as handoff_cleanup_impl
from scripts.acceptance.processes import operations as process_owner_impl
from scripts.acceptance.private_cli.tests.dispatch.fixture import DispatchCase


class HandoffCleanupTests(DispatchCase):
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
