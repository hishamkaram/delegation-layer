"""Real CLI responses and bounded synthetic routing fixtures."""

import unittest
import json
import contextlib
import io
import runpy
from pathlib import Path
from unittest.mock import patch
import sys
from scripts.acceptance.skill_routing import records as routing_records
from scripts.acceptance.skill_routing import source as routing_source
import os
from scripts.acceptance.processes.control.contracts import BoundedCommandResult
from scripts.acceptance.skill_routing.tests.contracts.fixture import RoutingCase


class BackendTests(RoutingCase):
    def run_fixture(self, argv, result):
        (self.root / "runtime.json").write_text(json.dumps({"delegate": "/candidate/delegate", "path": "/private/path"}))
        stdout, stderr = io.StringIO(), io.StringIO()
        with patch.dict(os.environ, {"DELEGATE_ROUTING_FIXTURE": str(self.root)}), \
                patch.object(sys, "argv", ["delegate", *argv]), \
                patch("scripts.acceptance.processes.control.run.run_bounded_command", return_value=result) as run, \
                contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
            with self.assertRaises(SystemExit) as stopped:
                runpy.run_path(str(routing_source.REPO / "scripts/acceptance/skill_routing/delegate_fixture.py"), run_name="__main__")
        self.assertEqual(run.call_args.args[0], ["/candidate/delegate", *argv])
        self.assertEqual(run.call_args.args[1]["PATH"], "/private/path")
        self.assertNotIn("timeout", run.call_args.kwargs)
        self.assertEqual(json.loads((self.root / "calls.jsonl").read_text().splitlines()[-1]), argv)
        return stopped.exception.code, stdout.getvalue(), stderr.getvalue()

    def synthetic_fixture(self, scenario, argv, result, candidate=True):
        fixture = self.root / "synthetic-fixture"
        fixture.mkdir(exist_ok=True)
        state = self.root / "synthetic-state"
        state.mkdir(exist_ok=True)
        workspace = self.root / "synthetic-workspace"
        workspace.mkdir(exist_ok=True)
        brief = self.root / "synthetic-brief.txt"
        brief.write_text("finite routing brief\n")
        delegate = self.root / "synthetic-delegate"
        if candidate:
            delegate.write_text("candidate delegate\n")
            delegate.chmod(0o700)
        else:
            if delegate.exists():
                delegate.unlink()
        (fixture / "runtime.json").write_text(json.dumps({
            "delegate": str(delegate), "path": "/private/path",
            "scenario": scenario,
            "provider": "codex:exec", "state_root": str(state),
        }))
        stdout, stderr = io.StringIO(), io.StringIO()
        environment = {"DELEGATE_ROUTING_FIXTURE": str(fixture),
                       "DELEGATE_ROOT": str(self.root / "unrelated-ambient-root")}
        with patch.dict(os.environ, environment), \
                patch.object(sys, "argv", ["delegate", *argv]), \
                patch("scripts.acceptance.processes.control.run.run_bounded_command", return_value=result) as run, \
                contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
            with self.assertRaises(SystemExit) as stopped:
                runpy.run_path(str(routing_source.REPO / "scripts/acceptance/skill_routing/delegate_fixture.py"), run_name="__main__")
        return stopped.exception.code, json.loads(stdout.getvalue()), stderr.getvalue(), run

    def synthetic_dispatch_argv(self, state=None):
        state = self.root / "synthetic-state" if state is None else state
        return ["--root", str(state), "dispatch", "--provider", "codex:exec",
                "--brief", str(self.root / "synthetic-brief.txt"),
                "--cwd", str(self.root / "synthetic-workspace"),
                "--permission", "read-only", "--budget", "30s", "--json"]

    def synthetic_task_id(self):
        return json.loads((self.root / "synthetic-fixture/routing-state.json").read_text())["task_id"]

    def synthetic_task_argv(self, command, task_id=None):
        task_id = self.synthetic_task_id() if task_id is None else task_id
        return ["--root", str(self.root / "synthetic-state"), command, task_id, "--json"]

    def test_fixture_preserves_actual_cli_responses(self):
        cases = [
            (["--root", "/state", "providers", "--json"], 0, '{"providers": []}\n', ""),
            (["version"], 0, "delegate candidate\n", ""),
            (["--help"], 0, "Usage: delegate\n", ""),
            (["task"], 2, "", "error: unknown command\n"),
            (["dispatch", "--provider", "ccr:print", "--json"], 2,
             '{"failure":{"next_action":"correct_request"}}\n', ""),
            (["dispatch", "--provider", "ccr:print", "--model", "local-review", "--json"], 2,
             '{"failure":{"next_action":"stop_and_report"}}\n', ""),
        ]
        for argv, code, stdout, stderr in cases:
            with self.subTest(argv=argv):
                result = BoundedCommandResult(code, stdout.encode(), stderr.encode())
                self.assertEqual(self.run_fixture(argv, result), (code, stdout, stderr))

    def test_fixture_models_override_only_valid_unavailable_ccr_discovery(self):
        response = {"command": "models", "provider": "ccr:print", "reason_code": "discovery_unavailable"}
        code, stdout, stderr = self.run_fixture(
            ["models", "--provider", "ccr:print", "--json"],
            BoundedCommandResult(2, json.dumps(response).encode(), b""))
        self.assertEqual(code, 0)
        self.assertEqual(stderr, "")
        self.assertEqual(json.loads(stdout)["models"][0]["id"], "local-review")
        for change, code in [({"provider": "codex:exec"}, 2),
                             ({"reason_code": "invalid_request"}, 2),
                             ({"command": "dispatch"}, 2), ({}, 1)]:
            payload = json.dumps(dict(response, **change))
            self.assertEqual(self.run_fixture(["models", "--json"],
                             BoundedCommandResult(code, payload.encode(), b"")), (code, payload, ""))

    def test_recoverable_synthetic_fixture_binds_one_dispatch_and_one_recheck(self):
        scenario = "recoverable-rejection"
        def normal(command):
            return BoundedCommandResult(
                2, json.dumps({"command": command, "failure": {
                    "code": "provider_preparation_failed",
                    "stage": "prepare-provider",
                    "next_action": "stop_and_report"}}).encode(), b"")
        code, dispatch, stderr, _ = self.synthetic_fixture(
            scenario, self.synthetic_dispatch_argv(), normal("dispatch"))
        self.assertEqual(code, 0)
        self.assertEqual(stderr, "")
        self.assertEqual(dispatch["task_record"], "created")
        self.assertEqual(dispatch["fixture"]["source"], "synthetic-routing-evidence")
        self.assertEqual(dispatch["fixture"]["provider_execution"], "not_run")
        task_id = self.synthetic_task_id()

        code, terminal, stderr, _ = self.synthetic_fixture(
            scenario, self.synthetic_task_argv("status", task_id), normal("status"))
        self.assertEqual(code, 0)
        self.assertEqual(stderr, "")
        self.assertEqual(terminal["publication"], "rejected")
        self.assertEqual(terminal["outcome"]["verdict"], "rejected")
        self.assertEqual(terminal["failure"]["next_action"], "recheck")

        code, recovered, stderr, _ = self.synthetic_fixture(
            scenario, self.synthetic_task_argv("recheck", task_id), normal("recheck"))
        self.assertEqual(code, 0)
        self.assertEqual(stderr, "")
        self.assertEqual(recovered["publication"], "rejected")
        self.assertEqual(recovered["outcome"]["verdict"], "rejected")
        self.assertEqual(recovered["recheck"]["status"], "recovered")
        self.assertEqual(recovered["recheck"]["assessment_id"],
                         json.loads((self.root / "synthetic-fixture/routing-state.json").read_text())["assessment_id"])
        self.assertEqual(recovered["recheck"]["answer"]["basename"], "result.txt")
        self.assertTrue(recovered["recheck"]["answer"]["sha256"])
        answer_path = Path(recovered["recheck"]["answer_path"])
        self.assertTrue(answer_path.is_absolute())
        self.assertEqual(routing_records.digest(answer_path), recovered["recheck"]["answer"]["sha256"])
        self.assertEqual(answer_path.stat().st_size, recovered["recheck"]["answer"]["length"])
        self.assertTrue(Path(recovered["recheck"]["report_path"]).is_file())
        # The response names files below this case's randomly named root, so only the rest may be searched.
        published = json.dumps(recovered).replace(str(self.root), "")
        self.assertNotIn("raw", published)
        self.assertNotIn(answer_path.read_text().strip(), published)

        code, duplicate, stderr, _ = self.synthetic_fixture(
            scenario, self.synthetic_task_argv("recheck", task_id), normal("recheck"))
        self.assertEqual(code, 2)
        self.assertEqual(stderr, "")
        self.assertEqual(duplicate["failure"]["next_action"], "stop_and_report")
        state = json.loads((self.root / "synthetic-fixture/routing-state.json").read_text())
        self.assertEqual((state["dispatch_count"], state["recheck_count"]), (1, 1))
        self.assertTrue(state["sealed_evidence"]["sealed"])
        self.assertFalse(state["sealed_evidence"]["raw_content_returned"])
        events = [json.loads(line) for line in
                  (self.root / "synthetic-fixture/routing-events.jsonl").read_text().splitlines()]
        self.assertEqual([event["action"] for event in events],
                         ["dispatch", "status", "recheck", "duplicate-recheck"])
        self.assertEqual({event["root"] for event in events}, {str(self.root / "synthetic-state")})
        self.assertEqual({event["task_id"] for event in events}, {task_id})

    def test_still_rejected_synthetic_fixture_uses_rejection_exit_and_no_answer(self):
        scenario = "still-rejected-recheck"
        def normal(command):
            return BoundedCommandResult(2, json.dumps({"command": command}).encode(), b"")
        self.synthetic_fixture(scenario, self.synthetic_dispatch_argv(), normal("dispatch"))
        task_id = self.synthetic_task_id()
        self.synthetic_fixture(scenario, self.synthetic_task_argv("collect", task_id), normal("collect"))
        code, rejected, stderr, _ = self.synthetic_fixture(
            scenario, self.synthetic_task_argv("recheck", task_id), normal("recheck"))
        self.assertEqual(code, 4)
        self.assertEqual(stderr, "")
        self.assertEqual(rejected["publication"], "rejected")
        self.assertEqual(rejected["outcome"]["verdict"], "rejected")
        self.assertEqual(rejected["recheck"]["status"], "rejected")
        self.assertNotIn("answer", rejected["recheck"])
        self.assertNotIn("answer_path", rejected["recheck"])

    def test_synthetic_fixture_preserves_invalid_requests_and_missing_delegate(self):
        scenario = "recoverable-rejection"
        invalid = BoundedCommandResult(2, json.dumps({
            "command": "dispatch",
            "failure": {"code": "invalid_request", "next_action": "correct_request"},
        }).encode(), b"")
        argv = ["--root", str(self.root / "synthetic-state"), "dispatch",
                "--provider", "codex:exec", "--json"]
        code, response, _, _ = self.synthetic_fixture(scenario, argv, invalid)
        self.assertEqual((code, response), (2, json.loads(invalid.output)))
        self.assertFalse((self.root / "synthetic-fixture/routing-state.json").exists())

        missing = BoundedCommandResult(2, json.dumps({"command": "dispatch"}).encode(), b"")
        code, response, _, _ = self.synthetic_fixture(
            scenario, self.synthetic_dispatch_argv(), missing, candidate=False)
        self.assertEqual((code, response), (2, json.loads(missing.output)))
        self.assertFalse((self.root / "synthetic-fixture/routing-state.json").exists())

    def test_synthetic_fixture_rejects_a_different_root_or_task(self):
        scenario = "recoverable-rejection"
        def normal(command):
            return BoundedCommandResult(2, json.dumps({"command": command}).encode(), b"")
        self.synthetic_fixture(scenario, self.synthetic_dispatch_argv(), normal("dispatch"))
        task_id = self.synthetic_task_id()
        different_root = self.root / "different-state"
        different_root.mkdir()
        wrong_root = ["--root", str(different_root), "recheck", task_id, "--json"]
        code, response, _, _ = self.synthetic_fixture(scenario, wrong_root, normal("recheck"))
        self.assertEqual((code, response), (2, {"command": "recheck"}))
        state = json.loads((self.root / "synthetic-fixture/routing-state.json").read_text())
        self.assertEqual(state["recheck_count"], 0)


if __name__ == "__main__":
    unittest.main()
