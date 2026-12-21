"""Require workspace-local leases and bound timeout briefs."""

import sys
from pathlib import Path
from argparse import Namespace
from contextlib import ExitStack
import subprocess
import tempfile
from unittest.mock import patch
import scripts.acceptance.native.lifecycle as acceptance_lifecycle

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.directories import operations as directories_operations
from scripts.acceptance.native.tests.support import adjacent_runner_bundle
from scripts.acceptance.native import workflow as gate
from scripts.acceptance.native.constants import TIMEOUT_RESUME_SOURCE_BUDGET_NANOS
from scripts.acceptance.native.timeouts import TIMEOUT_SOURCE_TOOL_TIMEOUT_MS
from scripts.acceptance.native.tests.leasefixture import TimeoutLeaseFixture


class TimeoutBriefTests(TimeoutLeaseFixture):
    def test_timeout_brief_uses_harness_fifo_leases_and_portable_shell_syntax(self):
        with tempfile.TemporaryDirectory(prefix="native-timeout-brief-") as directory, ExitStack() as resources:
            operation = self._timeout_lease_operation(Path(directory), resources)
            brief = operation.timeout_brief("timeout-source").read_text()
            command = brief.split("`", 2)[1]

            self.assertIn(str(operation.timeout_state.parent_fifo), command)
            self.assertIn(str(operation.timeout_state.child_fifo), command)
            self.assertIn(operation.timeout_state.parent_ready_marker, command)
            self.assertIn(operation.timeout_state.child_ready_marker, command)
            self.assertTrue(command.startswith("set -eu; "))
            self.assertIn("exec 3>", command)
            self.assertIn("exec 4>", command)
            self.assertIn("exec sleep 600", command)
            self.assertIn("wait", command)
            for forbidden in ("process_ref", "/proc", "pgrep", "$!", "ps -"):
                self.assertNotIn(forbidden, command)
            syntax = subprocess.run(["sh", "-n", "-c", command], capture_output=True,
                                    text=True, check=False)
            self.assertEqual(syntax.returncode, 0, syntax.stderr)
            operation._cleanup_timeout_leases()

    def test_timeout_brief_requires_one_foreground_call_that_outlives_the_budget(self):
        with tempfile.TemporaryDirectory(prefix="native-timeout-brief-call-") as directory, ExitStack() as resources:
            operation = self._timeout_lease_operation(Path(directory), resources)
            brief = operation.timeout_brief("timeout-source").read_text()
            operation._cleanup_timeout_leases()
        self.assertEqual(brief.count("`"), 2)
        self.assertIn("Make exactly one native shell tool call, in the foreground", brief)
        self.assertIn(f"set it to {TIMEOUT_SOURCE_TOOL_TIMEOUT_MS} milliseconds", brief)
        self.assertGreater(TIMEOUT_SOURCE_TOOL_TIMEOUT_MS * 1_000_000,
                           TIMEOUT_RESUME_SOURCE_BUDGET_NANOS)
        self.assertIn("Do not run the command in the background", brief)
        self.assertIn("do not run the command again or retry it", brief)
        self.assertIn("do not reply before the supervisor budget ends the turn", brief)

    def test_timeout_leases_are_inside_the_native_workspace_write_boundary(self):
        for provider in ("codex:exec", "opencode:run"):
            with self.subTest(provider=provider):
                self._assert_timeout_leases_inside_workspace(provider)

    def _assert_timeout_leases_inside_workspace(self, provider: str) -> None:
        with tempfile.TemporaryDirectory(prefix="native-timeout-root-unit-") as directory:
            root = Path(directory)
            output = root / "evidence"
            output.mkdir()
            home = root / "home"
            delegate, runner = adjacent_runner_bundle(root)
            args = Namespace(
                provider=provider, mode="workspace-write", scenario="timeout-resume",
                discover_models=False, output=str(output), delegate=str(delegate),
                runner=str(runner), pueue="/bin/sh", pueued="/bin/sh",
                provider_executable="/bin/sh", model=None, effort=None,
            )
            with patch.object(Path, "home", return_value=home), \
                    patch.object(gate, "reject_tmp"), \
                    patch.object(gate, "require_discovery"), \
                    patch.object(acceptance_lifecycle, "require_native_cleanup_observers", return_value=root):
                operation = gate.NativeAcceptance(args)
            try:
                self.assertEqual(
                    operation.timeout_state.directory.parent,
                    operation.workspace,
                )
                self.assertTrue(all(
                    lease.path.is_relative_to(operation.workspace)
                    for lease in operation.timeout_state.leases.values()
                ))
                self.assertEqual((operation.provider, operation.scenario),
                                 (provider, "timeout-resume"))
                self.assertTrue(operation.ops.managed_runner)
                if provider == "opencode:run":
                    self.assertIsNone(operation.git)
            finally:
                self.assertTrue(operation._cleanup_timeout_leases())
                self.assertTrue(directories_operations.rollback_owned_directories(
                    operation.owned_directories))

    def test_timeout_resume_brief_names_the_previous_provider_session_neutrally(self):
        with tempfile.TemporaryDirectory(prefix="native-timeout-resume-brief-") as directory, ExitStack() as resources:
            operation = self._timeout_lease_operation(Path(directory), resources)
            resume = operation.timeout_brief("timeout-resume", resume=True).read_text()
            source = operation.timeout_brief("timeout-source").read_text()

            self.assertIn("Continue the exact previous provider session.", resume)
            self.assertNotIn("Codex", resume)
            self.assertNotIn("Codex", source)
            self.assertIn(f"`{operation.timeout_state.resume_marker}` followed by one newline", resume)
            self.assertIn(operation.timeout_state.marker_file.name, resume)
            self.assertIn(operation.timeout_state.resume_file.name, resume)
            self.assertIn("`DELEGATION_TIMEOUT_RESUMED`", resume)
            command = source.split("`", 2)[1]
            for lease in operation.timeout_state.leases.values():
                self.assertIn(str(lease.path), command)
            self.assertIn(operation.timeout_state.parent_ready_marker, command)
            self.assertIn(operation.timeout_state.child_ready_marker, command)
            self.assertIn(operation.timeout_state.marker, command)
            self.assertIn("exec sleep 600", command)
            operation._cleanup_timeout_leases()
