"""Preserve version and platform selection for each pinned tool."""

from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest import mock

from scripts.maintainability.static import tools, shellcheck, python as pytools, runtime


class StaticToolTests(unittest.TestCase):
    def test_default_verification_requires_type_and_security_tool_versions(self):
        with tempfile.TemporaryDirectory() as directory, mock.patch.object(runtime, "ROOT", Path(directory)), \
                mock.patch.object(tools.sys, "argv", ["tools.py", "verify"]), \
                mock.patch.object(tools, "python_tools") as python, \
                mock.patch.object(tools, "node_tools"), mock.patch.object(runtime, "require_banner"):
            self.assertEqual(tools.main(), 0)
        self.assertEqual(python.call_args_list,
                         [mock.call("lint", install=False), mock.call("diagnostics", install=False)])

    def test_shellcheck_has_all_supported_targets(self):
        for system in ("Linux", "Darwin"):
            for machine in ("x86_64", "aarch64"):
                name, digest = shellcheck.shellcheck_target(system, machine)
                self.assertIn(system.lower(), name)
                self.assertEqual(len(digest), 64)
                int(digest, 16)
        with self.assertRaises(ValueError):
            shellcheck.shellcheck_target("Windows", "x86_64")

    def test_exact_pin_required(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "requirements.txt"
            path.write_text("ruff==0.15.20 \\\n    --hash=sha256:123\n")
            self.assertEqual(pytools.requirement_version(path, "ruff"), "0.15.20")
            path.write_text("ruff>=0.15.20\n")
            with self.assertRaises(ValueError):
                pytools.requirement_version(path, "ruff")

    def test_banner_mismatch_and_tool_failure_are_rejected(self):
        with mock.patch.object(runtime.subprocess, "run", return_value=subprocess.CompletedProcess([], 0, "ruff 0.15.200\n")):
            with self.assertRaisesRegex(ValueError, "received 'ruff 0.15.200'"):
                runtime.require_banner(["ruff", "--version"], "ruff 0.15.20")
        with mock.patch.object(runtime.subprocess, "run", side_effect=subprocess.CalledProcessError(2, "ruff")):
            with self.assertRaises(subprocess.CalledProcessError):
                runtime.require_banner(["ruff", "--version"], "ruff 0.15.20")

    def test_version_mismatch_diagnostic_is_bounded_and_escaped(self):
        for stdout, stderr in (("x" * 500, ""), ("", "wrong\x1b[31m\nbanner")):
            with self.subTest(stdout=bool(stdout)), mock.patch.object(
                    runtime.subprocess, "run", return_value=subprocess.CompletedProcess([], 0, stdout, stderr)):
                with self.assertRaises(ValueError) as raised:
                    runtime.require_banner(["ruff", "--version"], "ruff 0.15.20")
                observed = (stdout + stderr).strip()[:200]
                self.assertIn(f"received {observed!r}", str(raised.exception))
                self.assertNotIn("x" * 201, str(raised.exception))
                self.assertNotIn("\x1b", str(raised.exception))

    def test_ty_version_accepts_build_metadata_but_requires_exact_version(self):
        for payload in ('{"version":"0.0.97","commit_info":null}',
                        '{"version":"0.0.97","commit_info":{"short":"58e168c67","date":"2026-11-04"}}'):
            with self.subTest(payload=payload), mock.patch.object(
                    pytools.subprocess, "run", return_value=subprocess.CompletedProcess([], 0, payload)) as run:
                pytools.require_ty_version(Path("/tools/ty"), "0.0.97")
                self.assertEqual(run.call_args.args[0], ["/tools/ty", "version", "--output-format", "json"])
        for payload in ('{"version":"0.0.970"}', '{"version":"0.0.96"}',
                        '{"commit_info":null}', '[]', 'not JSON'):
            with self.subTest(payload=payload), mock.patch.object(
                    pytools.subprocess, "run", return_value=subprocess.CompletedProcess([], 0, payload)):
                with self.assertRaises(ValueError):
                    pytools.require_ty_version(Path("/tools/ty"), "0.0.97")


if __name__ == "__main__":
    unittest.main()
