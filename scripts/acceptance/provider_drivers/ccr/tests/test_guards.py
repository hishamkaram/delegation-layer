"""Effective CPU guard policy for positive CCR admissions."""

import argparse
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
import scripts.acceptance.provider_drivers.ccr.fixture as gate


class FixtureGuardSelectionTests(unittest.TestCase):
    def test_positive_dispatch_and_resume_preserve_intent_with_explicit_cpu_opt_out(self):
        class PositiveFixture(gate.FixtureAcceptance):
            def task_command_prefix(self) -> list[object]:
                return ["delegate"]

        run = PositiveFixture.__new__(PositiveFixture)
        run.provider, run.mode = "ccr:print", "read-only"
        run.workspace = Path("/workspace")
        run.args = argparse.Namespace(model="ok", effort=None, cpu_guard=False)
        for predecessor in (None, "b" * 32):
            with self.subTest(predecessor=predecessor):
                argv = run.dispatch_argv("a" * 32, Path("/brief"), predecessor)
                self.assertEqual(argv.count("--cpu-guard=false"), 1)
                self.assertNotIn("--memory-guard=false", argv)
                self.assertEqual(argv[argv.index("--provider") + 1], "ccr:print")
                self.assertEqual(argv[argv.index("--permission") + 1], "read-only")
                if predecessor:
                    self.assertEqual(argv[argv.index("--resume-task") + 1], predecessor)
        run.args.cpu_guard = True
        self.assertFalse(any(str(arg).startswith("--cpu-guard")
                             for arg in run.dispatch_argv("a" * 32, Path("/brief"))))

    def test_ci_applies_opt_out_only_to_macos_positive_admissions(self):
        workflow = Path(__file__).resolve().parents[5] / ".github/workflows/ccr-integration.yml"
        step = workflow.read_text().split("      - name: Prove foreground lifecycle using real CLIs\n", 1)[1].split("      - name:", 1)[0]
        body = step.split("        run: |\n", 1)[1]
        script = "\n".join(line[10:] for line in body.splitlines())
        with tempfile.TemporaryDirectory(prefix="ccr-guard-selection-") as directory:
            root = Path(directory)
            stub = root / "python3"
            stub.write_text(f"#!{sys.executable}\nimport json, os, sys\n"
                            "with open(os.environ['GUARD_CALLS'], 'a') as output:\n"
                            "    output.write(json.dumps(sys.argv[1:]) + '\\n')\n")
            stub.chmod(0o755)
            for platform, disabled in (("macOS", True), ("Linux", False)):
                with self.subTest(platform=platform):
                    record = root / platform
                    env = {"PATH": str(root) + os.pathsep + os.defpath, "RUNNER_OS": platform,
                           "GITHUB_WORKSPACE": str(root / "checkout"), "HOME": str(root / "home"),
                           "GUARD_CALLS": str(record)}
                    result = subprocess.run(["bash", "-euo", "pipefail", "-c", script],
                                            env=env, capture_output=True, text=True, timeout=10, check=False)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    calls = [json.loads(line) for line in record.read_text().splitlines()]
                    self.assertEqual(len(calls), 3)
                    self.assertEqual(calls[0][:3], ["-m", "unittest", "discover"])
                    for call in calls[1:]:
                        self.assertEqual(call[0], "scripts/acceptance/provider_drivers/ccr/fixture.py")
                        self.assertEqual("--cpu-guard=false" in call, disabled)
                    self.assertIn("--refusal-cleanup", calls[2])


if __name__ == "__main__":
    unittest.main()
