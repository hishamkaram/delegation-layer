"""Check admitted task identity and proof before reuse."""

import hashlib
import json
from pathlib import Path
import sys
import time
import unittest
from unittest.mock import patch

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.private_cli.scheduler import cases as cases
from scripts.acceptance.supervisor.config_policy import config_for
from scripts.acceptance.supervisor.configuration import supervisor_binding
from scripts.acceptance.private_cli.scheduler.occurrences import MINUTE_NS
from scripts.acceptance.private_cli.scheduler.occurrences import Occurrence
from scripts.acceptance.private_cli.scheduler.tests.driver import DriverFixture
from scripts.acceptance.private_cli.scheduler.tests.driver import FIRST_ID
from scripts.acceptance.private_cli.scheduler.tests.driver import ROOT_ID
from scripts.acceptance.private_cli.scheduler.tests.driver import SCHEDULE_ID
from scripts.acceptance.private_cli.scheduler.tests.driver import SECOND_ID


class SchedulerAdmissionTests(DriverFixture):
    def admitted_case(self):
        case = self.case(self.service())
        self.lifetime.old_libexec = self.base / "libexec"
        self.lifetime.old_libexec.mkdir()
        directory = self.state / "tasks" / FIRST_ID
        directory.mkdir(parents=True)
        # Presence gates are local; the public Status response below owns the
        # validated admission verdict, not a second task-record interpreter.
        for name in ("meta.json", "supervisor.ref.json"):
            (directory / name).write_text("{}\n")
        case.fixture.old_daemon_marker.touch()
        supervisor = self.state / ".supervisor"
        supervisor.mkdir()
        for name in ("pueue", "pueued"):
            installed = self.lifetime.old_libexec / name
            installed.write_text("#!/bin/sh\nexit 0\n")
            installed.chmod(0o700)
        config = supervisor / "pueue.yml"
        config_data = json.dumps(config_for(supervisor)).encode()
        config.write_bytes(config_data)
        binding = supervisor_binding(
            self.lifetime.old_libexec / "pueue", config, supervisor,
            hashlib.sha256(config_data).hexdigest(), "pueue 4.0.4",
        )
        binding["daemon_executable"] = str(self.lifetime.old_libexec / "pueued")
        (supervisor / "supervisor.identity.json").write_text(json.dumps({
            "schema_version": 1, "binding": binding,
        }))
        daemon_identity = {field: binding[field] for field in (
            "config_path", "config_digest", "resolved_config_sha256", "endpoint",
        )}
        daemon_identity.update(executable=binding["daemon_executable"], executable_identity="installed-path-v1")
        (supervisor / "daemon.identity.json").write_text(json.dumps(daemon_identity))
        # Shape observed in service-linux-final-1/003-status: no task_record.
        response = {"schema_version": 1, "command": "status", "root_id": ROOT_ID, "task_id": FIRST_ID,
                    "admission": "admitted", "liveness": "running", "publication": "unknown",
                    "supervisor": {"matched": True, "state": "running", "numeric_task_id": 0}}
        return case, Occurrence(FIRST_ID, SCHEDULE_ID, MINUTE_NS), response

    def test_actual_admitted_status_shape_without_task_record_is_accepted(self):
        case, row, response = self.admitted_case()
        self.assertNotIn("task_record", response)
        with patch.object(case, "command", return_value=response):
            self.assertIs(case.await_admitted(row), response)

    def test_admission_rejects_status_for_a_different_root_or_task(self):
        case, row, response = self.admitted_case()
        for field in ("root_id", "task_id"):
            with (self.subTest(field=field), patch.object(case, "command", return_value={**response, field: SECOND_ID})):
                with self.assertRaisesRegex(RuntimeError, "identity changed"):
                    case.await_admitted(row)

    def test_unadmitted_or_invalid_status_cannot_satisfy_admission(self):
        case, row, response = self.admitted_case()
        case.deadline = time.monotonic()
        for admission in ("unknown", "not-admitted", "created", None):
            with (self.subTest(admission=admission),
                  patch.object(case, "command", return_value={**response, "admission": admission})):
                with self.assertRaisesRegex(RuntimeError, "scheduled task admission"):
                    case.await_admitted(row)

    def test_published_outcome_proves_admission_after_running_window(self):
        case, row, _admitted = self.admitted_case()
        # Shape observed in upgrade-chain-macOS-1 (run 48937997554): a short
        # task published before the first poll and Status reported admission
        # as unknown beside its committed outcome.
        published = {"schema_version": 1, "command": "status", "root_id": ROOT_ID, "task_id": row.task_id,
                     "admission": "unknown", "liveness": "undetermined", "publication": "committed",
                     "outcome": {"schema_version": 1, "root_id": ROOT_ID, "task_id": row.task_id,
                                 "verdict": "committed"}}
        for publication in ("committed", "rejected"):
            response = {**published, "publication": publication}
            with self.subTest(publication=publication), patch.object(case, "command", return_value=response):
                self.assertIs(case.await_admitted(row), response)

    def test_unpublished_or_foreign_outcome_cannot_satisfy_admission(self):
        case, row, _admitted = self.admitted_case()
        case.deadline = time.monotonic()
        outcome = {"schema_version": 1, "root_id": ROOT_ID, "task_id": row.task_id, "verdict": "committed"}
        base = {"schema_version": 1, "command": "status", "root_id": ROOT_ID, "task_id": row.task_id,
                "admission": "unknown", "liveness": "undetermined", "publication": "committed", "outcome": outcome}
        for name, change in (("pending", {"publication": "pending"}), ("unknown", {"publication": "unknown"}),
                             ("no outcome", {"outcome": None}),
                             ("foreign task", {"outcome": {**outcome, "task_id": SECOND_ID}}),
                             ("foreign root", {"outcome": {**outcome, "root_id": SECOND_ID}})):
            with (self.subTest(name), patch.object(case, "command", return_value={**base, **change})):
                with self.assertRaisesRegex(RuntimeError, "scheduled task admission"):
                    case.await_admitted(row)

    def test_admitted_status_with_operational_fault_is_rejected(self):
        case, row, response = self.admitted_case()
        for fault in ({"error": "unreadable task evidence"}, {"failure": {"code": "evidence_fault"}}):
            with self.subTest(fault=fault), patch.object(case, "command", return_value={**response, **fault}):
                with self.assertRaisesRegex(RuntimeError, "operational failure"):
                    case.await_admitted(row)

    def test_in_flight_partial_execution_remains_pending_until_admitted(self):
        case, row, admitted = self.admitted_case()
        meta = self.state / "tasks" / row.task_id / "meta.json"
        prepared = meta.read_bytes()
        meta.unlink()
        partial = {"schema_version": 1, "command": "schedule", "root_id": ROOT_ID, "task_id": row.task_id,
                   "error": "schedule query failed (invalid_evidence)",
                   "schedule_query_error": {"code": "invalid_evidence"},
                   "schedule_execution": {"complete": False, "occurrence": {
                       "schedule_id": SCHEDULE_ID, "task_id": row.task_id,
                       "due": "1970-01-01T00:01:00Z", "reservation": "active"}}}

        for field, value in (("root_id", SECOND_ID), ("task_id", SECOND_ID), ("command", "status")):
            with (self.subTest(field=field), patch.object(case, "command", return_value={**partial, field: value}),
                  self.assertRaisesRegex(RuntimeError, "response identity changed")):
                case.await_admitted(row)
        for fault in (None, {"code": "query_failed"}, {"code": "identity_mismatch"}):
            with (self.subTest(fault=fault),
                  patch.object(case, "command", return_value={**partial, "schedule_query_error": fault}),
                  self.assertRaisesRegex(RuntimeError, "execution inspection failed")):
                case.await_admitted(row)

        def poll_twice(predicate, **_options):
            self.assertIsNone(predicate())
            meta.write_bytes(prepared)
            return predicate()

        with (patch.object(case, "command", side_effect=[partial, admitted]) as command,
              patch.object(cases, "wait_until", side_effect=poll_twice)):
            self.assertEqual(case.await_admitted(row), admitted)
        self.assertEqual(command.call_args_list[0].args[1:], (["schedule", "execution", row.task_id], (0, 1)))
        self.assertNotIn("scheduler_admission_failure", case.receipt.details)

    def test_admitted_status_still_requires_durable_files_and_cold_daemon_evidence(self):
        case, row, response = self.admitted_case()
        case.deadline = time.monotonic()
        directory = self.state / "tasks" / FIRST_ID
        for path in (directory / "meta.json", directory / "supervisor.ref.json", case.fixture.old_daemon_marker):
            with self.subTest(file=path.name), patch.object(case, "command", return_value=response):
                content = path.read_bytes()
                path.unlink()
                try:
                    with self.assertRaises(RuntimeError):
                        case.await_admitted(row)
                finally:
                    path.write_bytes(content)

    def test_admitted_status_does_not_bypass_canonical_supervisor_pair_validation(self):
        case, row, response = self.admitted_case()
        (self.state / ".supervisor" / "supervisor.identity.json").write_text("{}\n")
        with patch.object(case, "command", return_value=response):
            with self.assertRaisesRegex(RuntimeError, "state-root supervisor binding has an unsupported representation"):
                case.await_admitted(row)


if __name__ == "__main__":
    unittest.main()
