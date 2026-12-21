"""Session reuse, predecessor publication and exact continuation binding."""

from __future__ import annotations
from pathlib import Path
import json
import os
import tempfile
import unittest
from unittest import mock
from scripts.acceptance.testing.record_fixtures import object_at
import scripts.acceptance.workspaces.cli as driver
import scripts.acceptance.workspaces.scenarios.operations as scenario_operations
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.processes.operations import Processes
from scripts.acceptance.workspaces.tests.driver.identities import TASK_ID
from scripts.acceptance.workspaces.tests.driver.identities import WORKSPACE_ID


class ContinuationTests(unittest.TestCase):
    def test_fixture_session_marker_parses_first_turn_and_exact_resume(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve()
            provider_bin, waiters = root / "bin", root / "waiters"
            provider_bin.mkdir()
            waiters.mkdir()
            marker = root / "session.json"
            gate = root / "gate"
            gate.touch(mode=0o600)
            driver._install_workspace_fixture(provider_bin, gate, waiters, "nonce", marker)
            owner = DirectoryOwner()
            try:
                processes = Processes(root / "captures", environment=dict(os.environ), owner=owner,
                                      environment_keys_only=True)
                prompts = (b"session probe\n", b"DELEGATE_PRIVATE_UPGRADE_WAIT\n",
                           b"DELEGATE_PRIVATE_SILENCE_WAIT\n")
                for index, prompt in enumerate(prompts):
                    for resumed in (False, True):
                        with self.subTest(prompt=prompt, resumed=resumed):
                            arguments = [str(provider_bin / "pi"), "--mode", "json"]
                            if resumed:
                                arguments.extend(["--session", driver.FIXTURE_SESSION])
                            process = processes.run(f"{index}-{resumed}", arguments, root, stdin=prompt)
                            self.assertEqual(json.loads(marker.read_text()), {
                                "schema_version": 1, "session": driver.FIXTURE_SESSION, "resumed": resumed,
                            })
                            events = [json.loads(line) for line in process.output().splitlines()]
                            expected_session = {"type": "session", "id": driver.FIXTURE_SESSION}
                            self.assertEqual(events[0], expected_session)
                            self.assertEqual([event for event in events if event["type"] == "session"],
                                             [expected_session])
                self.assertEqual(processes.pending(), [])
            finally:
                owner.rollback()

    def test_continue_admits_once_and_observes_status_first(self):
        context = mock.Mock(spec=driver.WorkspaceContext)
        context.state = Path("/state")
        context.environment = {}
        context.command_lock = mock.MagicMock()
        context.attempted_task_ids = []
        predecessor = {
            "task_id": TASK_ID,
            "workspace_id": WORKSPACE_ID,
            "root_id": "e" * 32,
        }
        successor_id = "f" * 32
        events: list[str] = []
        continue_response = {
            "task_id": successor_id,
            "task_record": "created",
            "admission": "admitted",
            "parent_task_id": TASK_ID,
            "root_id": predecessor["root_id"],
            "workspace": {"id": WORKSPACE_ID, "state": "busy"},
        }

        def control(_context, _args, **kwargs):
            events.append(kwargs["label"])
            if kwargs["label"] == "continue":
                return 0, continue_response
            if kwargs["label"] == "first-status":
                return 0, {"task_id": successor_id, "status": "queued"}
            raise AssertionError("unexpected control: " + kwargs["label"])

        with (
            mock.patch.object(scenario_operations, "_control", side_effect=control) as control_mock,
            mock.patch.object(
                scenario_operations,
                "_wait_workspace",
                return_value={"root_id": predecessor["root_id"],
                              "workspace": {"id": WORKSPACE_ID, "state": "retained",
                                            "path": "/workspace"}},
            ),
            mock.patch.object(
                driver.uuid, "uuid4", return_value=mock.Mock(hex="1" * 32),
            ) as generated,
        ):
            successor = driver._continue(
                context, predecessor, brief=Path("/resume-brief"),
                task_budget=driver.TIMEOUT_CONTINUE_TASK_BUDGET,
            )
            generated.assert_not_called()

        self.assertEqual(events, ["continue", "first-status"])
        self.assertEqual(context.attempted_task_ids, [successor_id])
        context.add_task.assert_called_once_with(successor_id)
        context.add_workspace.assert_called_once_with(WORKSPACE_ID)
        continue_args = control_mock.call_args_list[0].args[1]
        self.assertEqual(
            continue_args,
            [
                "--root", "/state", "continue", "--task", TASK_ID,
                "--brief", "/resume-brief", "--budget",
                driver.TIMEOUT_CONTINUE_TASK_BUDGET, "--json",
            ],
        )
        self.assertEqual(successor["parent_task_id"], TASK_ID)
        self.assertEqual(successor["workspace_id"], WORKSPACE_ID)

    def test_continue_failure_is_retained_without_task_bookkeeping_or_retry(self):
        context = mock.Mock(spec=driver.WorkspaceContext)
        context.state = Path("/state")
        context.environment = {}
        context.command_lock = mock.MagicMock()
        context.attempted_task_ids = []
        predecessor = {
            "task_id": TASK_ID,
            "workspace_id": WORKSPACE_ID,
            "root_id": "e" * 32,
        }
        successor_id = "f" * 32
        response = {
            "task_id": successor_id,
            "task_record": "not_created",
            "admission": "rejected",
            "failure": {
                "code": "continuation_unavailable",
                "next_action": "stop_and_report",
            },
        }
        with (
            mock.patch.object(scenario_operations, "_control", return_value=(1, response)) as control_mock,
            mock.patch.object(
                driver.uuid, "uuid4", return_value=mock.Mock(hex=successor_id),
            ),
        ):
            with self.assertRaisesRegex(RuntimeError, "did not durably create task"):
                driver._continue(
                    context, predecessor, brief=Path("/resume-brief"),
                    task_budget=driver.TIMEOUT_CONTINUE_TASK_BUDGET,
                )
        self.assertEqual(control_mock.call_count, 1)
        context.add_task.assert_not_called()
        self.assertEqual(context.attempted_task_ids, [successor_id])

    def test_continuation_binding_proves_prior_session_cwd_and_workspace(self):
        with tempfile.TemporaryDirectory() as temporary:
            state = Path(temporary)
            root_id = "e" * 32
            predecessor_id = TASK_ID
            successor_id = "f" * 32
            workspace_path = "/owned/managed-workspace"
            (state / "root.json").write_text(json.dumps({"root_id": root_id}))
            for task_id in (predecessor_id, successor_id):
                directory = state / "tasks" / task_id
                directory.mkdir(parents=True)
                record = {
                    "task_id": task_id,
                    "root_id": root_id,
                    "provider": "pi:json",
                    "canonical_cwd": workspace_path,
                    "workspace": {"id": WORKSPACE_ID},
                }
                if task_id == successor_id:
                    record["prior_session"] = {
                        "provider": "pi:json",
                        "conversation_id": driver.FIXTURE_SESSION,
                        "predecessor_task_id": predecessor_id,
                    }
                (directory / "task.json").write_text(json.dumps(record))
                (directory / "provider.ref.json").write_text(json.dumps({
                    "root_id": root_id,
                    "task_id": task_id,
                    "provider": "pi:json",
                    "conversation_id": driver.FIXTURE_SESSION,
                }))
            context = mock.Mock(spec=driver.WorkspaceContext)
            context.state = state
            predecessor = {
                "task_id": predecessor_id,
                "workspace_id": WORKSPACE_ID,
                "root_id": root_id,
            }
            successor = {
                "task_id": successor_id,
                "workspace_id": WORKSPACE_ID,
                "root_id": root_id,
                "workspace": {
                    "workspace": {"id": WORKSPACE_ID, "path": workspace_path},
                },
            }
            evidence = driver._validate_continuation_binding(
                context, predecessor, successor, driver.FIXTURE_SESSION,
            )
            self.assertEqual(object_at(evidence, "prior_session")["predecessor_task_id"], predecessor_id)
            self.assertEqual(evidence["canonical_cwd"], workspace_path)
            self.assertEqual(evidence["workspace_id"], WORKSPACE_ID)

    def test_continuation_snapshot_preserves_absent_predecessor_publication(self):
        with tempfile.TemporaryDirectory() as temporary:
            context = mock.Mock(spec=driver.WorkspaceContext)
            context.state = Path(temporary)
            directory = context.state / "tasks" / TASK_ID
            directory.mkdir(parents=True)
            for name in ("task.json", "meta.json", "brief.md", "provider.started.json",
                         "provider.ref.json"):
                (directory / name).write_bytes(b"immutable fixture\n")
            snapshot = driver._immutable_task_snapshot(context, TASK_ID)
            self.assertIsNone(snapshot["outcome.json"])
            self.assertIsNone(snapshot["provider.exit"])
            driver._assert_immutable_task_snapshot(context, TASK_ID, snapshot)
            (directory / "outcome.json").write_bytes(b"invented predecessor outcome\n")
            with self.assertRaisesRegex(RuntimeError, "created an absent predecessor record"):
                driver._assert_immutable_task_snapshot(context, TASK_ID, snapshot)


if __name__ == "__main__":
    unittest.main()
