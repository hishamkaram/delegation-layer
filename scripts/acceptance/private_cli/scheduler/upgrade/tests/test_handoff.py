"""Generation selection and preservation across the supervisor handoff."""

from dataclasses import replace
from copy import deepcopy
import sqlite3
from unittest.mock import Mock, patch

from scripts.acceptance.private_cli.scheduler import releases
from scripts.acceptance.private_cli.scheduler.upgrade import snapshot as upgrade_snapshot
from scripts.acceptance.private_cli.scheduler.occurrences import Occurrence, json_object
from scripts.acceptance.private_cli.scheduler.tests.fixture import SchedulerFixture
from scripts.acceptance.private_cli.scheduler.upgrade import handoff
from scripts.acceptance.private_cli.scheduler.upgrade.doctor import observe_doctor
from scripts.acceptance.private_cli.scheduler.upgrade.history import require_history_coverage
from scripts.acceptance.private_cli.scheduler.upgrade.observations import rows_for


class UpgradeSelectionTests(SchedulerFixture):

    def test_handoff_selects_candidate_for_every_later_command_and_restart(self):
        case = self.case(use_default=False)
        case.upgraded = True
        self.assertEqual(case.delegate, self.fixture.upgraded_install / "delegate")
        self.lifetime.upgraded_libexec = self.base / "new-libexec"
        self.assertEqual(case.supervisor_directory, self.lifetime.upgraded_libexec)

    def test_transition_refuses_live_old_host_before_any_candidate_command(self):
        case = self.case(use_default=False)
        with patch.object(case, "command") as command:
            with self.assertRaisesRegex(RuntimeError, "old host Wait"):
                handoff.transition(case, Mock(), releases.RELEASES[0], candidate_version="0.6.1")
        command.assert_not_called()
        self.assertFalse(case.upgraded)

    def doctor_response(self, compatibility="migration_required", *, current=False):
        candidate = self.base / "new-libexec"
        relation = "current" if current else "different"
        role = {"relation": relation, "selected_availability": "present", "recorded_availability": "present"}
        return {
            "installation": {"scope": "installation_bundle", "verification": "filesystem_metadata",
                             "compatibility": "not_checked", "status": "observed", "roles": {
                "delegate": {"path": str(self.fixture.upgraded_delegate_binary), "status": "available"},
                "delegate_run": {"path": str(self.fixture.upgraded_runner_binary), "status": "available"},
                "pueue": {"path": str(candidate / "pueue"), "status": "available"},
                "pueued": {"path": str(candidate / "pueued"), "status": "available"}}},
            "supervisor": {"binding": "present", "liveness": "not_checked", "active_work": "unknown",
                           "installation_binding": {"scope": "loaded_bundle", "verification": "filesystem_metadata",
                                                    "relation": relation, "client": dict(role), "daemon": dict(role)}},
            "issues": [] if current else [{"code": "supervisor_installation_differs", "area": "supervisor",
                "next_step": "Run delegate supervisor ensure-owner --json with the same state root to inspect the installed pair handoff; metadata does not prove daemon termination."}],
            "scheduler": {"compatibility": compatibility, "verification": "read_only",
                          "issues": [] if compatibility == "compatible" else [{"code": compatibility, "area": "scheduler"}]},
        }

    def test_doctor_accepts_exact_candidate_drift_before_supervisor_handoff(self):
        case = self.case(use_default=False)
        case.upgraded = True
        case.lifetime.upgraded_libexec = self.base / "new-libexec"
        (case.fixture.state / ".scheduler").mkdir()
        response = self.doctor_response()
        self.assertNotEqual(case.lifetime.old_libexec, case.lifetime.upgraded_libexec)
        def command(_name, arguments, expected=(0,)):
            self.assertEqual(arguments, ["doctor"])
            self.assertEqual(expected, (2,), "installed pair drift must require exactly doctor exit2")
            return response
        with patch.object(case, "command", side_effect=command):
            observe_doctor(case, "before", "migration_required")

    def test_doctor_requires_canonical_roles_instead_of_installation_links(self):
        case = self.case(use_default=False)
        case.upgraded = True
        case.lifetime.upgraded_libexec = self.base / "new-libexec"
        (case.fixture.state / ".scheduler").mkdir()
        self.assertNotEqual(case.fixture.upgraded_delegate_binary, case.fixture.upgraded_install / "delegate")
        self.assertNotEqual(case.fixture.upgraded_runner_binary, case.fixture.upgraded_install / "delegate-run")
        response = self.doctor_response()
        with patch.object(case, "command", return_value=response):
            observe_doctor(case, "canonical", "migration_required")
        for role, linked_name in (("delegate", "delegate"), ("delegate_run", "delegate-run")):
            linked = deepcopy(response)
            observed_installation = json_object(linked["installation"])
            roles = json_object(observed_installation["roles"])
            roles[role] = {"path": str(case.fixture.upgraded_install / linked_name), "status": "available"}
            observed_installation["roles"] = roles
            linked["installation"] = observed_installation
            with self.subTest(role=role), patch.object(case, "command", return_value=linked), self.assertRaisesRegex(RuntimeError, "selected candidate installation"):
                observe_doctor(case, "linked", "migration_required")

    def test_doctor_must_preserve_database_and_sidecars_and_keep_advisory_separate(self):
        case = self.case(use_default=False)
        case.upgraded = True
        case.lifetime.upgraded_libexec = self.base / "new-libexec"
        directory = case.fixture.state / ".scheduler"
        directory.mkdir()
        database = directory / "schedules.sqlite"
        database.write_bytes(b"controlled database evidence")
        response = self.doctor_response()
        with patch.object(case, "command", return_value=response):
            observe_doctor(case, "before", "migration_required")
        def changed(*_args):
            (directory / "schedules.sqlite-journal").write_bytes(b"new sidecar")
            return response
        with patch.object(case, "command", side_effect=changed), self.assertRaisesRegex(RuntimeError, "sidecars"):
            observe_doctor(case, "changed", "migration_required")

    def test_transition_keeps_drift_until_supervisor_handoff_then_requires_current(self):
        state = self.fixture.state
        (state / ".scheduler").mkdir()
        self.lifetime.upgraded_libexec = self.base / "new-libexec"
        for release in releases.RELEASES:
            with self.subTest(baseline=release.version):
                case = self.case(use_default=False)
                case.service.stopped = True
                case.root_id = "a" * 32
                before = upgrade_snapshot.StoreSnapshot(release.schema, case.root_id, (), ())
                reliability = tuple((name, ("id",), ()) for name in upgrade_snapshot.RELIABILITY_TABLES)
                after = replace(before, version=2, tables=reliability)
                responses = {
                    "doctor-before-migration": (["doctor"], 2, self.doctor_response(
                        "migration_required" if release.schema == 1 else "compatible")),
                    "scheduler-migrate": (["scheduler", "migrate"], 0,
                                          {"root_id": case.root_id, "scheduler": {"state": "migrated"}}),
                    "doctor-after-migration": (["doctor"], 2, self.doctor_response("compatible")),
                    "supervisor-migrate": (["supervisor", "migrate"], 0, {}),
                    "doctor-after-supervisor-migration": (["doctor"], 0, self.doctor_response("compatible", current=True)),
                }
                observed = []
                def command(name, arguments, expected=(0,)):
                    argv, code, response = responses[name]
                    self.assertEqual(arguments, argv)
                    self.assertEqual(expected, (code,))
                    observed.append(name)
                    return response
                with patch.object(case, "command", side_effect=command), patch.object(handoff, "snapshot", return_value=after):
                    handoff.transition(case, before, release, candidate_version="0.7.0")
                self.assertEqual(observed, list(responses))

    def test_doctor_rejects_unexpected_drift_binding_selection_and_scheduler_advisory(self):
        case = self.case(use_default=False)
        case.upgraded = True
        case.lifetime.upgraded_libexec = self.base / "new-libexec"
        (case.fixture.state / ".scheduler").mkdir()
        for fault in ("missing_issue", "extra_issue", "wrong_issue", "current_binding", "missing_role",
                      "old_selection", "wrong_scheduler", "scheduler_write", "extra_scheduler_issue"):
            changed = self.doctor_response()
            supervisor = json_object(changed["supervisor"])
            binding = json_object(supervisor["installation_binding"])
            installation = json_object(changed["installation"])
            roles = json_object(installation["roles"])
            scheduler = json_object(changed["scheduler"])
            if fault == "missing_issue":
                changed["issues"] = []
            elif fault == "extra_issue":
                changed["issues"] = [{"code": "supervisor_installation_differs", "area": "supervisor"},
                                     {"code": "observation_incomplete", "area": "root"}]
            elif fault == "wrong_issue":
                changed["issues"] = [{"code": "observation_incomplete", "area": "supervisor"}]
            elif fault == "current_binding":
                binding["relation"] = "current"
            elif fault == "missing_role":
                daemon = json_object(binding["daemon"])
                daemon["recorded_availability"] = "missing"
                binding["daemon"] = daemon
            elif fault == "old_selection":
                client = json_object(roles["pueue"])
                client["path"] = str(self.base / "libexec/pueue")
                roles["pueue"] = client
            elif fault == "wrong_scheduler":
                scheduler["compatibility"] = "compatible"
            elif fault == "scheduler_write":
                scheduler["verification"] = "read_write"
            else:
                scheduler["issues"] = [{"code": "migration_required", "area": "scheduler"},
                                       {"code": "observation_incomplete", "area": "scheduler"}]
            supervisor["installation_binding"] = binding
            installation["roles"] = roles
            changed.update(supervisor=supervisor, installation=installation, scheduler=scheduler)
            with self.subTest(fault=fault), patch.object(case, "command", return_value=changed), self.assertRaises(RuntimeError):
                observe_doctor(case, "before", "migration_required")

    def test_occurrence_poll_retries_only_native_contention(self):
        case = self.case(use_default=False)
        busy = sqlite3.OperationalError("controlled lock")
        busy.sqlite_errorcode = sqlite3.SQLITE_BUSY
        row = Occurrence("a" * 32, "b" * 32, 60_000_000_000)
        with patch.object(case, "discover", side_effect=[busy, (row,)]):
            self.assertEqual(rows_for(case, row.schedule_id, 1), (row,))
        with patch.object(case, "discover", side_effect=sqlite3.OperationalError("bad database")):
            with self.assertRaises(sqlite3.OperationalError):
                rows_for(case, row.schedule_id, 1)

    def test_history_requires_every_skipped_minute_and_exact_occurrence_identity(self):
        from scripts.acceptance.private_cli.scheduler.occurrences import Occurrence
        rows = (Occurrence("a" * 32, "b" * 32, 60_000_000_000), Occurrence("c" * 32, "b" * 32, 180_000_000_000))
        entries = [{"kind": "occurrence", "occurrence": {"task_id": row.task_id,
                    "due": "1970-01-01T00:0" + minute + ":00Z"}} for row, minute in zip(rows, ("1", "3"))]
        response: dict[str, object] = {"schedule_history": {"entries": entries + [{"kind": "skip", "skip": {
            "from": "1970-01-01T00:01:00Z", "to": "1970-01-01T00:02:00Z", "reason": "paused"}}]}}
        require_history_coverage(response, rows)
        with self.assertRaisesRegex(RuntimeError, "paused coverage"):
            require_history_coverage({"schedule_history": {"entries": entries}}, rows)
        huge = deepcopy(response)
        huge_history = json_object(huge["schedule_history"])
        huge_entries = huge_history["entries"]
        if not isinstance(huge_entries, list):
            self.fail("controlled history fixture omitted entries")
        huge_entries[1]["occurrence"]["due"] = "1970-01-01T05:00:00Z"
        with self.assertRaisesRegex(RuntimeError, "gap inventory"):
            require_history_coverage(huge, (rows[0], replace(rows[1], due_ns=300 * 60_000_000_000)))
