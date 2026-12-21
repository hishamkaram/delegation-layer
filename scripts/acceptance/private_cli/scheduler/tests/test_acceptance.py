"""Check driver finalization and collection under uncertain ownership."""

import json
from pathlib import Path
import sys
import unittest
from unittest.mock import Mock, patch

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.private_cli.scheduler import acceptance as application
from scripts.acceptance.private_cli.scheduler import cases as cases
from scripts.acceptance.private_cli.scheduler.occurrences import MINUTE_NS
from scripts.acceptance.private_cli.scheduler.occurrences import Occurrence
from scripts.acceptance.private_cli.scheduler.tests.driver import DriverFixture
from scripts.acceptance.private_cli.scheduler.tests.driver import FIRST_ID
from scripts.acceptance.private_cli.scheduler.tests.driver import ROOT_ID
from scripts.acceptance.private_cli.scheduler.tests.driver import SCHEDULE_ID


class SchedulerAcceptanceTests(DriverFixture):
    def test_finalizer_stops_service_and_rediscovers_before_canonical_cleanup(self):
        service = self.service()
        case = self.case(service)
        events = []
        failure = RuntimeError("case assertion failed")
        args = application.parse_arguments([])
        with (patch.object(service, "stop", side_effect=lambda: events.append("stop")),
              patch.object(case, "discover", side_effect=lambda: events.append("discover") or ()),
              patch.object(application, "finalize_fixture", side_effect=lambda *args: events.append("finalize"))):
            with self.assertRaisesRegex(RuntimeError, "case assertion failed"):
                application.finish_case(args=args, case=case, lifetime=self.lifetime, receipt=case.receipt, failure=failure)
        self.assertEqual(events, ["stop", "discover", "finalize"])

    def test_uncertain_service_stop_retains_directories_without_running_finalizer(self):
        service = self.service()
        case = self.case(service)
        with (patch.object(service, "stop", side_effect=TimeoutError("unknown service closure")),
              patch.object(case, "discover") as discover,
              patch.object(application, "finalize_fixture") as finalize):
            with self.assertRaisesRegex(RuntimeError, "fixture retained"):
                application.finish_case(args=application.parse_arguments([]), case=case, lifetime=self.lifetime,
                                        receipt=case.receipt, failure=None)
        finalize.assert_not_called()
        discover.assert_not_called()
        self.assertTrue(self.base.is_dir())
        recorded = json.loads(case.receipt.output.read_text())
        self.assertEqual(recorded["result"], "FAIL")
        self.assertEqual(recorded["cleanup"]["status"], "retained")

    def test_failed_discovery_after_stop_retains_and_never_shuts_down_supervisor(self):
        service = self.service()
        case = self.case(service)
        with (patch.object(service, "stop"), patch.object(case, "discover", side_effect=RuntimeError("unreadable store")),
              patch.object(application, "shutdown_terminal_private_supervisor") as shutdown,
              patch.object(application, "finalize_fixture") as finalize):
            with self.assertRaisesRegex(RuntimeError, "fixture retained"):
                application.finish_case(args=application.parse_arguments([]), case=case, lifetime=self.lifetime,
                                        receipt=case.receipt, failure=None)
        shutdown.assert_not_called()
        finalize.assert_not_called()
        self.assertTrue(self.base.is_dir())

    def test_success_requires_daemon_shutdown_before_unit_retirement_and_directory_cleanup(self):
        service = self.service()
        case = self.case(service)
        self.lifetime.private_config = self.state / ".supervisor" / "pueue.yml"
        self.lifetime.old_libexec = self.base / "libexec"
        self.lifetime.old_install = self.base / "selected-install"
        self.lifetime.delegate = self.base / "upgraded-install" / "delegate"
        events = []
        with (patch.object(service, "stop", side_effect=lambda: events.append("stop")),
              patch.object(case, "discover", side_effect=lambda: events.append("discover") or ()),
              patch.object(application, "shutdown_terminal_private_supervisor", side_effect=lambda *args, **kwargs: events.append("daemon")) as shutdown,
              patch.object(service, "retire", side_effect=lambda: events.append("retire")),
              patch.object(application, "finalize_fixture", side_effect=lambda *args: events.append("finalize"))):
            application.finish_case(args=application.parse_arguments([]), case=case, lifetime=self.lifetime,
                                    receipt=case.receipt, failure=None)
        self.assertEqual(events, ["stop", "discover", "daemon", "retire", "finalize"])
        self.assertEqual(shutdown.call_args.args[:2],
                         (self.lifetime.old_install / "delegate", self.lifetime.old_libexec / "pueue"))

    def test_collection_uses_existing_outcome_oracle_and_exact_task_closure(self):
        case = self.case(self.service())
        row = Occurrence(FIRST_ID, SCHEDULE_ID, MINUTE_NS)
        outcome = {"root_id": ROOT_ID, "task_id": FIRST_ID}
        collected = {**outcome, "publication": "committed"}
        closure = {"root_id": ROOT_ID, "tasks": {FIRST_ID: {
            "worker_wait": {"result": "success"}, "termination": {"scope_empty": True},
        }}}
        with (patch.object(case, "await_admitted"), patch.object(case, "command", return_value=collected),
              patch.object(cases, "verify_collected_outcome", return_value=(outcome, cases.EXPECTED_PAYLOAD)) as verify,
              patch.object(cases, "await_managed_lifetime_closure", return_value=closure) as closed):
            case.collect(row)
        verify.assert_called_once_with(collected, self.state / "tasks" / FIRST_ID, "committed")
        self.assertEqual(closed.call_args.args, (self.state, (FIRST_ID,)))
        self.assertEqual(case.receipt.counts["collected_task_count"], 1)

    def test_committed_publication_does_not_replace_worker_or_scope_closure(self):
        case = self.case(self.service())
        row = Occurrence(FIRST_ID, SCHEDULE_ID, MINUTE_NS)
        outcome = {"root_id": ROOT_ID, "task_id": FIRST_ID}
        collected = {**outcome, "publication": "committed"}
        for worker_result, empty in (("wait-error", True), ("success", False)):
            closure = {"root_id": ROOT_ID, "tasks": {FIRST_ID: {
                "worker_wait": {"result": worker_result}, "termination": {"scope_empty": empty},
            }}}
            with (self.subTest(worker_result=worker_result, empty=empty),
                  patch.object(case, "await_admitted"), patch.object(case, "command", return_value=collected),
                  patch.object(cases, "verify_collected_outcome", return_value=(outcome, cases.EXPECTED_PAYLOAD)),
                  patch.object(cases, "await_managed_lifetime_closure", return_value=closure)):
                with self.assertRaisesRegex(RuntimeError, "canonical"):
                    case.collect(row)
        self.assertEqual(case.receipt.counts["collected_task_count"], 0)

    def test_collection_selected_task_reader_does_not_replace_root_disposal_reader(self):
        case = self.case(self.service())
        row = Occurrence(FIRST_ID, SCHEDULE_ID, MINUTE_NS)
        outcome = {"root_id": ROOT_ID, "task_id": FIRST_ID}
        collected = {**outcome, "publication": "committed"}
        closure = {"root_id": ROOT_ID, "tasks": {FIRST_ID: {
            "worker_wait": {"result": "success"}, "termination": {"scope_empty": True},
        }}}
        selected_reader = Mock(return_value=closure)
        case.task_closure_reader = selected_reader
        with (patch.object(case, "await_admitted"), patch.object(case, "command", return_value=collected),
              patch.object(cases, "verify_collected_outcome", return_value=(outcome, cases.EXPECTED_PAYLOAD)),
              patch.object(cases, "await_managed_lifetime_closure") as root_reader,
              patch.object(cases, "await_managed_lifetime_closure_until", side_effect=
                           lambda state, ids, _deadline, *, reader: reader(state, ids))):
            case.collect(row)
        selected_reader.assert_called_once_with(self.state, (FIRST_ID,))
        root_reader.assert_not_called()
        self.assertIsNone(case.lifetime.closure_reader)
        self.assertEqual(case.receipt.counts["collected_task_count"], 1)


if __name__ == "__main__":
    unittest.main()
