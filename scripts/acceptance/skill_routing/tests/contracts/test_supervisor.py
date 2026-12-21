"""Deadline observation and supervisor lifetime evidence."""

import unittest
import tempfile
from unittest.mock import patch, Mock
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.skill_routing.firstfetch import observation as fetch_observation
from scripts.acceptance.skill_routing import finalization as routing_finalization
from scripts.acceptance.skill_routing import records as routing_records
from scripts.acceptance.skill_routing import supervisor as routing_supervisor
import shutil
import time
from scripts.acceptance.evidence import digests as evidence_digests
from scripts.acceptance.inspections import binding as inspections_binding
from scripts.acceptance.tasks import specification as tasks_specification
from scripts.acceptance.testing.resources import DirectoryPinOwner
from scripts.acceptance.skill_routing.tests.contracts.fixture import RoutingCase


class SupervisorTests(RoutingCase):
    def test_supervised_deadline_retains_running_work_without_signaling(self):
        owner = object.__new__(routing_supervisor.AttemptSupervisor)
        owner.run = self.root
        owner.daemon = Mock()
        owner.processes = Mock(entries=[])
        owner.task_id = "7"
        queued = Mock()
        queued.json.return_value = {"tasks": {"7": {"status": "Running"}}}
        owner.control = Mock(side_effect=[Mock(), queued])
        with patch.object(time, "sleep"), \
                patch.object(time, "monotonic", side_effect=[0, 0, 31]):
            with self.assertRaisesRegex(RuntimeError, "stop not observed"):
                owner.close()
        self.assertEqual([call.args for call in owner.control.call_args_list], [
            ("pause", "--all", "--wait"), ("status", "--json"),
        ])
        owner.daemon.wait.assert_not_called()
        self.assertFalse((self.root / "supervisor-closed.json").exists())

    def test_expected_observation_failure_stays_recorded_until_normal_done(self):
        owner = object.__new__(routing_supervisor.AttemptSupervisor)
        owner.run = self.root
        queued = self.root / "queued"
        queued.mkdir()
        (queued / "stdout").write_text("7")
        owner.control = Mock(return_value=Mock(directory=queued))
        owner.task_status = Mock(side_effect=["Running", "Running", {"Done": {"result": "Success"}}])
        source, scratch = self.root / "SKILL.md", self.root / "scratch"
        source.write_text("reviewed source")
        scratch.mkdir()
        transcript = self.root / "stdout.txt"
        transcript.write_text("malformed completed JSON\n")
        observer = fetch_observation.FirstFetchObserver(transcript, scratch, source, {
            "skill_sha256": routing_records.digest(source), "first_fetch_origin": "c" * 32})
        with patch.object(time, "sleep"):
            result = owner.execute(["/installed/claude"], "controlled prompt", 10, on_progress=observer.sample)
        self.assertEqual(result, {"result": "Success"})
        self.assertEqual(owner.task_status.call_count, 3)
        self.assertEqual(observer.observation.state, "invalid")
        with self.assertRaises(fetch_observation.FirstFetchObservationUnverified) as failure:
            observer.require_valid_state()
        self.assertEqual(failure.exception.reason, "native_evidence_invalid")
        self.assertEqual(owner.control.call_args.args[0], "add")

    def test_progress_callback_does_not_extend_the_supervised_deadline(self):
        owner = object.__new__(routing_supervisor.AttemptSupervisor)
        owner.run = self.root
        queued = self.root / "queued"
        queued.mkdir()
        (queued / "stdout").write_text("7")
        owner.control = Mock(return_value=Mock(directory=queued))
        owner.task_status = Mock(return_value="Running")
        progress = Mock()
        with patch.object(time, "sleep"), \
                patch.object(time, "monotonic", side_effect=[0, 0, 4]), \
                self.assertRaises(TimeoutError):
            owner.execute(["/installed/claude"], "controlled prompt", 3, on_progress=progress)
        progress.assert_called_once_with()
        owner.task_status.assert_called_once_with()

    def test_ordinary_capture_keeps_the_existing_execute_contract(self):
        owner = object.__new__(routing_supervisor.AttemptSupervisor)
        owner.run = self.root
        owner.execute = Mock(return_value={"result": "Success"})
        self.assertEqual(owner.capture("help", ["/installed/claude", "--help"]), self.root / "help/stdout.txt")
        owner.execute.assert_called_once_with(["/installed/claude", "--help"], "", 20, label="help")

    def test_supervisor_config_uses_canonical_temporary_directory(self):
        actual = self.root / "actual"
        actual.mkdir()
        alias = self.root / "alias"
        alias.symlink_to(actual, target_is_directory=True)
        run = self.root / "run"
        run.mkdir()
        created = actual / "created"
        created.mkdir()
        ownership = DirectoryOwner()
        with patch.object(tempfile, "mkdtemp", return_value=str(created)), \
                patch.object(shutil, "which", return_value="/mock/bin/tool"):
            owner = routing_supervisor.AttemptSupervisor(run, {}, ownership)
        self.assertEqual(owner.config, created / "pueue.json")
        config = routing_records.read_json(owner.config)
        self.assertEqual(config["shared"]["unix_socket_path"],
                         str(created / "run/p.sock"))
        self.assertEqual(routing_records.read_json(run / "supervisor.json")["config"], str(owner.config))
        ownership.rollback()

    def test_cleanup_removes_queued_work_before_shutdown(self):
        owner = object.__new__(routing_supervisor.AttemptSupervisor)
        owner.run = self.root
        owner.daemon = Mock()
        owner.processes = Mock(entries=[])
        queued = Mock()
        queued.json.return_value = {"tasks": {"8": {"status": {"Queued": {}}}}}
        empty = Mock()
        empty.json.return_value = {"tasks": {}}
        owner.control = Mock(side_effect=[Mock(), queued, Mock(), empty, Mock()])
        with patch.object(time, "sleep"):
            owner.close()
        self.assertEqual(owner.control.call_args_list[0].args, ("pause", "--all", "--wait"))
        self.assertEqual(owner.control.call_args_list[2].args, ("remove", "8"))
        self.assertNotIn(("kill", "--all"),
                         [call.args for call in owner.control.call_args_list])
        self.assertEqual(owner.control.call_args_list[-1].args, ("shutdown",))
        owner.daemon.wait.assert_called_once_with(30, expected=0)

    def test_nested_incomplete_lifetime_blocks_outer_shutdown(self):
        owner = object.__new__(routing_supervisor.AttemptSupervisor)
        owner.run = self.root / "run"
        owner.run.mkdir()
        owner.daemon = Mock()
        owner.processes = Mock(entries=[])
        state = self.root / "nested-state"
        state.mkdir()
        routing_records.write_json(state / "root.json", {
            "schema_version": 1, "root_id": "a" * 32,
            "created_at": "2026-10-13T00:00:00Z",
        })
        inspection = state / "inspections" / ("b" * 32)
        inspection.mkdir(parents=True)

        task_record: dict[str, object] = {
            "schema_version": 1, "root_id": "a" * 32, "task_id": "b" * 32,
            "provider": "fixture:test", "mode": "read-only", "canonical_cwd": "/fixture",
            "requested_config": {}, "budget_nanos": 60_000_000_000,
            "brief_sha256": "0" * 64, "brief_length": 1,
        }
        group = inspections_binding._inspection_group("a" * 32)
        routing_records.write_json(inspection / "request.json", {
            "schema_version": 1, "root_id": "a" * 32, "task_id": "b" * 32,
            "task": task_record,
            "task_sha256": evidence_digests.sha(tasks_specification._canonical_task_bytes(task_record)),
            "group": group, "label": group + "-" + "b" * 32,
            "created_at": "2026-10-13T00:00:01Z",
            "deadline": "2026-10-13T00:01:01Z",
            "binding": {
                "definition_revision": "fixture-v1", "definition_sha256": "c" * 64,
                "helper_executable": "/fixture/helper", "helper_sha256": "d" * 64,
                "worker_executable": "/fixture/worker", "worker_sha256": "e" * 64,
                "runner_ownership": "managed", "worker_exit_proof": "guardian-wait-v1",
                "supervisor": {
                    "client_executable": "/fixture/pueue", "client_sha256": "f" * 64,
                    "resolved_config_sha256": "1" * 64, "endpoint": "unix:/fixture/p.sock",
                    "config_path": "/fixture/pueue.yml", "config_digest": "2" * 64,
                    "observed_version": "pueue fixture",
                },
            },
        })
        request_sha = routing_records.digest(inspection / "request.json")
        routing_records.write_json(inspection / "receipt.json", {
            "schema_version": 1, "request_sha256": request_sha,
            "numeric_task_id": 37,
        })
        routing_records.write_json(inspection / "submission.json", {
            "schema_version": 1, "request_sha256": request_sha,
            "created_at": "2026-10-13T00:00:02Z",
        })
        owner.delegate_state_roots = {state}
        empty = Mock()
        empty.json.return_value = {"tasks": {}}
        owner.control = Mock(side_effect=[Mock(), empty])

        with self.assertRaisesRegex(RuntimeError, "managed inspection lifetime evidence is absent"):
            owner.close()

        self.assertNotIn(("shutdown",), [call.args for call in owner.control.call_args_list])
        self.assertTrue(state.exists())
        self.assertTrue((owner.run / "nested-lifetime-closure.json").is_file())

    def test_uncertain_daemon_start_keeps_attempt_unclosed_and_state_retained(self):
        tool = self.root / "bin" / "tool"
        tool.parent.mkdir()
        tool.write_bytes(b"recorded executable; the fake Popen never runs it\n")
        queue = self.root / "queue"
        queue.mkdir()
        run = self.root / "run"
        run.mkdir()
        ownership = DirectoryPinOwner(self)
        with patch.object(tempfile, "mkdtemp", return_value=str(queue)), \
                patch.object(shutil, "which", return_value=str(tool)):
            owner = routing_supervisor.AttemptSupervisor(run, {}, ownership)
        # The fake raises from inside Popen and creates no child.
        with patch("subprocess.Popen", side_effect=OSError("errpipe read failed")), \
                self.assertRaisesRegex(OSError, "errpipe read failed"):
            owner.start()
        capture = run / "processes" / "001-daemon"
        self.assertTrue((capture / "invocation.json").is_file())
        receipt = {"status": "unreviewed"}
        routing_finalization._finalize_routing_attempt(run, owner, ownership, receipt)
        self.assertEqual(receipt["status"], "failed")
        self.assertEqual(receipt["reason"], "supervisor_cleanup_unproven")
        self.assertEqual(routing_records.read_json(run / "receipt.json"), receipt)
        self.assertFalse(routing_records.read_json(run / "cleanup.json")["supervisor_shutdown_observed"])
        self.assertEqual(owner.processes.pending(), [{
            "pid": None, "argv": [str(tool), "-c", str(owner.config)], "directory": str(capture)}])
        self.assertEqual(sorted(path.name for path in capture.iterdir()),
                         ["invocation.json", "stderr", "stdout"])
        self.assertTrue((queue / "state").is_dir() and owner.config.is_file())
        self.assertFalse((run / "nested-lifetime-closure.json").exists())

    def test_unobserved_control_retains_ownership(self):
        owner = object.__new__(routing_supervisor.AttemptSupervisor)
        pending = Mock()
        pending.poll.return_value = None
        pending.wait.side_effect = RuntimeError("observation expired")
        owner.processes = Mock(entries=[pending])
        owner.daemon = None
        with self.assertRaisesRegex(RuntimeError, "observation expired"):
            owner.close()
        pending.wait.assert_called_once_with(1)


if __name__ == "__main__":
    unittest.main()
