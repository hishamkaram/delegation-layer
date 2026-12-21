"""Managed-workspace lineage orchestration and its shared operation owners."""

from __future__ import annotations
import json
from pathlib import Path
import tempfile
import unittest
from scripts.acceptance.testing.record_fixtures import object_at
from unittest import mock
import scripts.acceptance.workspaces.scenarios.application as application
import scripts.acceptance.workspaces.scenarios.lineage as lineage
import scripts.acceptance.workspaces.scenarios.operations as scenario_operations
import scripts.acceptance.workspaces.scenarios.workspace_operations as scenario_workspace_operations
from scripts.acceptance.workspaces.scenarios.context import WorkspaceContext
from scripts.acceptance.workspaces.scenarios.evidence import ReceiptFinalizer


class SharedHelperTests(unittest.TestCase):
    def test_scenario_binds_the_canonical_helpers_without_private_copies(self):
        self.assertIs(lineage._dispatch, scenario_operations._dispatch)
        self.assertIs(lineage._wait_capture, scenario_operations._wait_capture)
        self.assertIs(lineage._workspace_exec, scenario_workspace_operations._workspace_exec)
        for removed in ("_dispatch_child", "_wait_subject_capture", "_exec_script",
                        "child_dispatch_arguments"):
            self.assertFalse(hasattr(lineage, removed), removed)


class LineageApplicationTests(unittest.TestCase):
    def _arguments(self, output, *extra):
        return ["--source-root", str(application.REPOSITORY), "--output", str(output), *extra]

    def test_lineage_is_a_scenario_without_capacity_options(self):
        with tempfile.TemporaryDirectory() as temporary:
            output = Path(temporary) / "receipt.json"
            arguments = application._parse_args(self._arguments(output, "--scenario", "lineage"))
            self.assertEqual(arguments.scenario, "lineage")
            with self.assertRaises(SystemExit), mock.patch("sys.stderr"):
                application._parse_args(self._arguments(
                    output, "--scenario", "lineage", "--parallel-tasks", "3"))

    def test_failed_lineage_run_retains_the_completed_stages_in_the_receipt(self):
        context = mock.Mock(spec=WorkspaceContext)
        context.state = Path("/missing-proof-root/state")
        context.source_baseline = {}
        context.native_proofs = []

        def partial(_context, record):
            record.update({"completed_stages": ["parent-captured"], "current_stage": "busy-window"})
            raise RuntimeError("busy window failed")

        with tempfile.TemporaryDirectory() as temporary:
            finalizer = ReceiptFinalizer(Path(temporary) / "receipt.json", [], {})
            with (
                mock.patch.object(application, "build_source_manifest", return_value={}),
                mock.patch.object(application, "_run_lineage", side_effect=partial),
                mock.patch.object(application, "_assert_source_untouched") as untouched,
            ):
                with self.assertRaisesRegex(RuntimeError, "busy window failed"):
                    application._run(mock.Mock(scenario="lineage"), finalizer, context)
            untouched.assert_not_called()
            finalizer.finalize("failed", "busy window failed", {"authorized": False})
            details = json.loads((Path(temporary) / "receipt.json").read_text())["details"]
            self.assertEqual(details["scenario"], "lineage")
            self.assertEqual(object_at(details, "lineage")["current_stage"], "busy-window")
            self.assertEqual(object_at(details, "lineage")["completed_stages"], ["parent-captured"])

    def test_passed_lineage_run_proves_the_original_source_untouched(self):
        context = mock.Mock(spec=WorkspaceContext)
        context.state = Path("/missing-proof-root/state")
        context.source_baseline = {}
        context.native_proofs = []
        context.task_ids, context.workspace_ids, context.command_count = [], [], 0
        finalizer = ReceiptFinalizer(Path("/unused"), [], {})
        with (
            mock.patch.object(application, "build_source_manifest", return_value={}),
            mock.patch.object(application, "_run_lineage"),
            mock.patch.object(application, "_assert_source_untouched",
                              return_value={"status_empty": True}) as untouched,
        ):
            verdict, _reason = application._run(mock.Mock(scenario="lineage"), finalizer, context)
        self.assertEqual(verdict, "passed")
        untouched.assert_called_once_with(context)
        self.assertEqual(finalizer.details["source_final"], {"status_empty": True})


if __name__ == "__main__":
    unittest.main()
