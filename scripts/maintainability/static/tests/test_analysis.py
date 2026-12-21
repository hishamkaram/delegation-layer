"""Run the real check selection and prove its inventory and failure contracts."""

from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest import mock

from scripts.maintainability.static import analysis, inventory, invocation
from scripts.maintainability.static import runtime
from scripts.maintainability.static import proof as proofs


class StaticAnalysisTests(unittest.TestCase):
    def test_inventory_preserves_hidden_ancestor_and_spaces(self):
        root = Path("/.hidden/project directory")
        expected = [str(root / "a file.py"), str(root / "z.py")]
        output = b"\0".join(path.encode() for path in expected) + b"\0"
        with mock.patch.object(inventory.subprocess, "run", return_value=subprocess.CompletedProcess([], 0, output)) as run:
            self.assertEqual(inventory.source_paths("python", root=root), expected)
        run.assert_called_once_with(["go", "run", "./cmd/source-inventory", "--kind", "python"],
                                    cwd=root, capture_output=True, check=False, timeout=120)

    def test_empty_or_malformed_inventory_is_not_a_clean_scan(self):
        for output in (b"", b"\0", b"/repo/a.py", b"/repo/b.py\0/repo/a.py\0", b"/repo/a.py\0/repo/a.py\0"):
            with self.subTest(output=output), mock.patch.object(
                    inventory.subprocess, "run", return_value=subprocess.CompletedProcess([], 0, output)):
                with self.assertRaises(ValueError):
                    inventory.source_paths("python", root=Path("/repo"))

    def test_inventory_failure_preserves_diagnostic(self):
        failed = subprocess.CompletedProcess([], 2, b"", b"no maintained python sources\n")
        with mock.patch.object(inventory.subprocess, "run", return_value=failed):
            with self.assertRaisesRegex(ValueError, "exit 2.*no maintained python sources"):
                inventory.source_paths("python", root=Path("/repo"))

    def test_wrong_extension_or_external_path_is_rejected(self):
        for output in (b"/repo/file.sh\0", b"/outside/file.py\0"):
            with self.subTest(output=output), mock.patch.object(
                    inventory.subprocess, "run", return_value=subprocess.CompletedProcess([], 0, output)):
                with self.assertRaises(ValueError):
                    inventory.source_paths("python", root=Path("/repo"))

    def test_batching_keeps_every_argument_once(self):
        paths = ["a file.py", "b.py", "c.py"]
        batches = inventory.batches(paths, byte_limit=12)
        self.assertEqual([path for batch in batches for path in batch], paths)
        self.assertEqual(batches, [["a file.py"], ["b.py", "c.py"]])
        with self.assertRaises(ValueError):
            inventory.batches(["long-file.py"], byte_limit=4)

    def test_later_batch_failure_is_not_hidden(self):
        with mock.patch.object(analysis, "source_paths", return_value=["a.py", "b.py"]), mock.patch.object(
                analysis, "batches", return_value=[["a.py"], ["b.py"]]), mock.patch.object(
                analysis, "execute", side_effect=[0, 2]) as execute:
            self.assertEqual(analysis.run_check("python"), 2)
            self.assertEqual(execute.call_count, 2)

    def test_workflow_scope_has_no_suppression(self):
        command, language = invocation.commands("workflows")
        self.assertIsNone(language)
        self.assertNotIn("-ignore", command)
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            workflows = root / ".github/workflows"
            workflows.mkdir(parents=True)
            names = ("ci.yml", "ccr-integration.yml", "future.yaml", "release.yml", "notes.md")
            for name in names:
                (workflows / name).touch()
            with mock.patch.object(runtime, "ROOT", root):
                self.assertEqual(inventory.workflow_paths(), [
                    str(workflows / name) for name in ("ccr-integration.yml", "ci.yml", "future.yaml", "release.yml")])
        self.assertIn("--no-ignores", command)
        self.assertIn("--no-baseline", command)

    def test_empty_workflow_scope_is_not_a_clean_scan(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / ".github/workflows").mkdir(parents=True)
            with mock.patch.object(runtime, "ROOT", root):
                with self.assertRaisesRegex(ValueError, "no supported workflow"):
                    inventory.workflow_paths()

    def test_required_gate_runs_type_and_security_checks_and_preserves_failure(self):
        with mock.patch.object(analysis.sys, "argv", ["analysis.py", "all"]), mock.patch.object(
                analysis, "run_check", side_effect=[0, 0, 0, 0, 1, 0]) as run:
            self.assertEqual(analysis.main(), 1)
        self.assertEqual([call.args[0] for call in run.call_args_list],
                         ["python", "javascript", "shell", "workflows", "ty", "zizmor"])

    def test_proofs_use_the_same_commands_as_the_gate(self):
        with tempfile.TemporaryDirectory() as directory, mock.patch.object(proofs, "prove") as prove:
            proofs.lint_fixtures(Path(directory))
            checks = {"Ruff": "python", "ShellCheck": "shell", "ESLint": "javascript", "jactionlint": "workflows"}
            for call in prove.call_args_list:
                self.assertEqual(call.args[1], invocation.commands(checks[call.args[0].split()[0]])[0])
            prove.reset_mock()
            proofs.type_fixtures(Path(directory))
            self.assertEqual(prove.call_count, 2)
            for call in prove.call_args_list:
                self.assertEqual(call.args[1], invocation.commands("ty")[0])
            prove.reset_mock()
            proofs.security_fixtures(Path(directory))
            self.assertEqual(prove.call_count, 1)
            self.assertEqual(prove.call_args.args[1], invocation.commands("zizmor")[0])

    def test_killed_analyzer_is_not_a_clean_scan(self):
        with mock.patch.object(analysis.subprocess, "run", return_value=subprocess.CompletedProcess([], -9)):
            with self.assertRaisesRegex(ValueError, "signal 9"):
                analysis.execute(["fixture-analyzer"])


if __name__ == "__main__":
    unittest.main()
