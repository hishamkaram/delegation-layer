"""Workspace command arguments and observed checkout edits."""

from __future__ import annotations
import os
from pathlib import Path
import tempfile
import unittest
from unittest import mock
import scripts.acceptance.workspaces.scenarios.lineage as lineage
import scripts.acceptance.workspaces.scenarios.workspace_operations as scenario_workspace_operations
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.processes.operations import Processes
from scripts.acceptance.workspaces.scenarios.context import WorkspaceContext
from scripts.acceptance.workspaces.scenarios.source import _git_executable
from scripts.acceptance.workspaces.tests.ancestry import CHILD_ID
from scripts.acceptance.workspaces.tests.ancestry import FIRST_OPERATION
from scripts.acceptance.workspaces.tests.ancestry import PARENT_ID


class WorkspaceExecutionTests(unittest.TestCase):
    def _exec_arguments(self, **options):
        pending = {"workspace": {"id": PARENT_ID, "state": "busy", "next_action": "watch_workspace",
                                 "operation_id": FIRST_OPERATION}}
        finished = {"workspace": {"id": PARENT_ID, "state": "retained", "operation": {
            "operation_id": FIRST_OPERATION, "status": "succeeded", "command_exit": 0}}}
        context = mock.Mock(spec=WorkspaceContext)
        context.state = Path("/state")
        with (
            mock.patch.object(scenario_workspace_operations, "_control",
                              return_value=(3, pending)) as controlled,
            mock.patch.object(scenario_workspace_operations, "_wait_workspace", return_value=finished),
        ):
            result = scenario_workspace_operations._workspace_exec(
                context, {"workspace_id": PARENT_ID, "task_id": CHILD_ID}, **options)
        return result, controlled.call_args.args[1], controlled.call_args.kwargs["label"]

    def test_exec_defaults_to_the_fixture_command(self):
        result, arguments, label = self._exec_arguments()
        separator = arguments.index("--")
        self.assertEqual(tuple(arguments[separator + 1:]),
                         scenario_workspace_operations.FIXTURE_EXEC_COMMAND)
        self.assertIn(lineage.FIXTURE_FILE, arguments[-1])
        self.assertEqual((label, result["operation_id"], result["command_exit"]),
                         ("workspace-exec", FIRST_OPERATION, 0))

    def test_exec_passes_one_literal_script_argument_and_its_label(self):
        script = "set -eu\nprintf '%s\\n' 'a b' > \"x y\"\n"
        result, arguments, label = self._exec_arguments(
            command=("/bin/sh", "-c", script), label="workspace-exec-lineage")
        self.assertEqual(arguments[arguments.index("--") + 1:], ["/bin/sh", "-c", script])
        self.assertEqual((label, result["operation_id"]), ("workspace-exec-lineage", FIRST_OPERATION))


class CommitAndDirtyScriptTests(unittest.TestCase):
    def test_script_leaves_a_committed_prefix_and_uncommitted_cumulative_edits(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve()
            checkout = root / "checkout"
            checkout.mkdir()
            owner = DirectoryOwner()
            environment = {key: value for key, value in os.environ.items()
                           if not key.startswith("GIT_")}
            environment.update({"GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_NOSYSTEM": "1"})
            try:
                processes = Processes(root / "captures", environment=environment, owner=owner,
                                      environment_keys_only=True)
                git = _git_executable()

                def run(name, argv):
                    return processes.run(name, argv, checkout, stdin=b"").output()

                run("init", [git, "init", "--quiet"])
                (checkout / lineage.TRACKED_FILE).write_bytes(b"managed workspace source\n")
                run("add", [git, "add", "--", lineage.TRACKED_FILE])
                run("base", [git, "-c", "user.name=Base", "-c", "user.email=b@example.invalid",
                             "commit", "--quiet", "-m", "base"])
                base = run("base-oid", [git, "rev-parse", "HEAD"]).decode().strip()
                for name in (lineage.FIXTURE_FILE, lineage.REUSED_FILE):
                    (checkout / name).write_bytes(lineage.FINAL_TREE[name])
                run("intent", [git, "add", "-N", "--", lineage.FIXTURE_FILE, lineage.REUSED_FILE])
                run("clean", ["/bin/sh", "-c", lineage.clean_checkpoint_script(str(git))])
                clean_head = run("clean-head", [git, "rev-parse", "HEAD"]).decode().strip()
                self.assertNotEqual(clean_head, base)
                self.assertEqual(run("clean-status", [git, "status", "--porcelain=v1",
                                                       "--untracked-files=all"]), b"")
                run("script", ["/bin/sh", "-c", lineage.commit_and_dirty_script(str(git))])

                self.assertEqual(run("parent", [git, "rev-parse", "HEAD^"]).decode().strip(), clean_head)
                committed = run("committed", [git, "ls-tree", "-r", "--name-only", "HEAD"]).decode().split()
                self.assertIn(lineage.INTERMEDIATE_FILE, committed)
                self.assertNotIn(lineage.UNTRACKED_FILE, committed)
                status = run("status", [git, "status", "--porcelain=v1", "--untracked-files=all"]).decode()
                self.assertIn(" M " + lineage.TRACKED_FILE, status)
                self.assertIn("?? " + lineage.UNTRACKED_FILE, status)
                run("stage", [git, "add", "--all"])
                tree = run("tree", [git, "write-tree"]).decode().strip()
                for name, expected in lineage.FINAL_TREE.items():
                    blob = run("blob", [git, "cat-file", "blob", tree + ":" + name])
                    self.assertEqual(blob, expected, name)
                self.assertEqual(processes.pending(), [])
            finally:
                owner.rollback()


if __name__ == "__main__":
    unittest.main()
