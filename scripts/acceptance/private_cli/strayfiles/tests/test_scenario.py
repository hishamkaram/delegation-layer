"""Verify that the stray file proof notices each way a used state root can regress."""

import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.private_cli.strayfiles import scenario

TASKS = {"user": "1" * 32, "budget": "2" * 32, "silence": "3" * 32}
REFUSAL = 'The state root has an unexpected task entry "unexpected" at tasks/unexpected.'
TASK_REPLIES = {
    TASKS["user"]: {"status": "interrupted", "liveness": "ended", "continuation": {"resumable": False}},
    TASKS["budget"]: {"status": "timed_out", "liveness": "ended", "continuation": {"resumable": False}},
    TASKS["silence"]: {"status": "idle_timed_out", "liveness": "undetermined", "continuation": {"resumable": True}},
}


class StrayFileProofTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix="delegate-stray-files-")
        self.addCleanup(directory.cleanup)
        self.state = Path(directory.name) / "state"
        self.receipts = Path(directory.name) / "receipts"
        self.receipts.mkdir()
        for task_id in TASKS.values():
            (self.state / "tasks" / task_id / "stop").mkdir(parents=True)

    def prove(self, regress=lambda _command, _context, reply, code: (reply, code)):
        """Run the proof over a fixture Delegate whose healthy replies ``regress`` may change."""
        self.commands = []

        def run_json(_delegate, _env, args, *, receipt, expected=(0,), **_options):
            self.assertEqual(args[:2], ["--root", str(self.state)])
            command = args[2:-1]
            self.commands.append(command)
            context = {"planted": (self.state / "tasks" / ".DS_Store").exists(),
                       "refused": (self.state / scenario.BAD_ENTRY).exists(),
                       "prepared": any("--prepare-upgrade" in earlier for earlier in self.commands[:-1])}
            reply, code = regress(command, context, *healthy_reply(command, context))
            self.assertIn(code, expected)
            receipt.write_text(json.dumps({"exit_code": code, "response": reply}))
            return reply

        with patch.object(scenario, "run_json", side_effect=run_json):
            return scenario.prove_stray_files_ignored(
                delegate="delegate", env={}, state=self.state, task_ids=TASKS, receipts=self.receipts,
                capture_root=None)

    def assert_refused(self, message, regress):
        with self.assertRaisesRegex(RuntimeError, message):
            self.prove(regress)
        self.assertEqual(list(self.state.rglob(".DS_Store")), [])
        self.assertFalse((self.state / scenario.BAD_ENTRY).exists())

    def test_proof_plants_every_folder_and_leaves_the_root_as_it_was(self):
        before = sorted(self.state.rglob("*"))
        evidence = self.prove()
        self.assertEqual(evidence["planted_files"], 8)
        self.assertEqual(evidence["prepared_upgrade_phase"], "awaiting_installation")
        self.assertEqual(sorted(self.state.rglob("*")), before)
        self.assertEqual(self.commands.count(["supervisor", "ensure-owner", "--prepare-upgrade"]), 1)
        self.assertEqual(self.commands.count(["supervisor", "status"]), 5)

    def test_a_reply_changed_by_a_stray_file_is_named(self):
        def running(command, context, reply, code):
            if context["planted"] and command == ["status", TASKS["user"]]:
                return {**reply, "liveness": "running"}, 1
            return reply, code
        self.assert_refused("changed public replies: status-user$", running)

    def test_equally_broken_replies_do_not_pass_as_unchanged(self):
        def blocked(command, _context, reply, code):
            if command == ["supervisor", "status"]:
                return {"supervisor_control": {**reply["supervisor_control"], "migration_readiness": "unknown"}}, 1
            return reply, code
        self.assert_refused("not ready before the comparison", blocked)

    def test_an_unnamed_entry_fails_for_each_command_that_must_name_it(self):
        general = {"kind": "observation", "reason_code": "runtime_evidence_unreadable", "next_action": "stop_and_report"}
        cases = {
            "supervisor status did not name": (["supervisor", "status"], {"supervisor_control": {"first_blocker": general}}, 1),
            "doctor did not name": (["doctor"], {"issues": []}, 0),
            "prune did not name": (["tasks", "prune", "--older-than", "30d"], {"error": "evidence fault"}, 1),
        }
        for message, (broken, reply, code) in cases.items():
            with self.subTest(command=broken):
                self.assert_refused(message, lambda command, context, healthy, healthy_code: (
                    (reply, code) if context["refused"] and command == broken else (healthy, healthy_code)))

    def test_a_prepared_upgrade_neither_hides_an_entry_nor_is_hidden(self):
        def silent(command, context, reply, code):
            if context["prepared"] and context["refused"] and command == ["supervisor", "status"]:
                return healthy_reply(command, {**context, "refused": False})
            return reply, code

        def hidden(command, context, reply, code):
            if context["prepared"] and not context["refused"] and command == ["supervisor", "status"]:
                return healthy_reply(command, {**context, "prepared": False})
            return reply, code
        self.assert_refused("supervisor status did not name", silent)
        self.assert_refused("hid the prepared upgrade", hidden)

    def test_a_changed_or_removed_stray_file_is_refused(self):
        def rewrite(path):
            path.write_bytes(b"changed")
        for change, error in ((rewrite, RuntimeError), (Path.unlink, FileNotFoundError)):
            def tamper(command, _context, reply, code):
                if "--prepare-upgrade" in command:
                    change(self.state / "tasks" / ".DS_Store")
                return reply, code
            with self.subTest(change=change), self.assertRaises(error):
                self.prove(tamper)

    def test_a_write_into_the_refused_folder_is_refused(self):
        def write(command, context, reply, code):
            if context["refused"] and command == ["doctor"]:
                (self.state / scenario.BAD_ENTRY / "record.json").write_text("{}")
            return reply, code
        self.assert_refused("wrote into a folder that is not a task", write)

    def test_a_preparation_that_stays_blocked_is_refused(self):
        def draining(command, _context, reply, code):
            if "--prepare-upgrade" in command:
                reply["supervisor_control"]["upgrade"]["phase"] = "draining"
            return reply, code
        self.assert_refused("blocked the upgrade preparation", draining)


def healthy_reply(command, context):
    """Mirror the reply fields and exit codes that the proof reads."""
    if command[0] in ("status", "collect"):
        return dict(TASK_REPLIES[command[1]]), 0 if command[0] == "status" else 1
    if "--prepare-upgrade" in command:
        return {"supervisor_control": {"next_action": "install_then_complete_upgrade",
                                       "upgrade": {"phase": "awaiting_installation"}}}, 0
    if command == ["doctor"]:
        issue = {"code": "state_entry_unexpected", "area": "root", "next_step": REFUSAL}
        return {"issues": [issue] if context["refused"] else []}, 2 if context["refused"] else 0
    if command[:2] == ["tasks", "prune"]:
        prune = {"counts": {"examined": 3}, "refusals": {"too_recent": 3}, "complete": not context["refused"]}
        return ({"prune": prune, "error": REFUSAL}, 1) if context["refused"] else ({"prune": prune}, 0)
    control = {"state": "ready", "active_work": "none", "migration_readiness": "clear", "next_action": "none"}
    if context["prepared"]:
        control.update(state="blocked", active_work="unknown", migration_readiness="unknown",
                       next_action="install_then_complete_upgrade")
    if context["refused"]:
        control.update(migration_readiness="unknown", next_action="stop_and_report", first_blocker={
            "kind": "root", "entry": scenario.BAD_ENTRY, "reason_code": "state_entry_unexpected",
            "next_action": "check_root"})
    return {"supervisor_control": control}, 1 if context["refused"] else 0


if __name__ == "__main__":
    unittest.main()
