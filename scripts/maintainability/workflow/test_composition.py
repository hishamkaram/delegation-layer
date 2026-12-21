"""The aggregate executes each expensive suite once and keeps focused checks."""

from pathlib import Path
import shlex
import subprocess
import unittest


class CheckWorkflowTests(unittest.TestCase):
    def test_content_target_keeps_required_checks_without_full_suites(self):
        root = Path(__file__).resolve().parents[3]
        result = subprocess.run(
            ["make", "--no-print-directory", "-n", "check-docs"], cwd=root,
            capture_output=True, text=True, timeout=20, check=False)
        self.assertEqual(result.returncode, 0, result.stderr)
        commands = [shlex.split(line) for line in result.stdout.splitlines()
                    if line.startswith(("go ", "python3 "))]
        self.assertEqual(commands.count(["go", "run", "./cmd/check-organization"]), 1)
        suites = [command for command in commands if command[:2] == ["go", "test"]]
        self.assertEqual(suites, [["go", "test", "-count=1", "./internal/app/nativecatalog", "-run",
                                   "^TestProviderGuideMatchesNativeCatalog$"]])
        python = [command for command in commands if command[:3] == ["python3", "-m", "unittest"]]
        self.assertCountEqual(python, [
            ["python3", "-m", "unittest", "discover", "-s", "scripts/maintainability/skills/tests",
             "-t", "scripts", "-p", "test_*.py", "-v"],
            ["python3", "-m", "unittest", "discover", "-s", "scripts/acceptance/skill_routing/tests/contracts",
             "-t", "scripts", "-p", "test_*.py", "-v"],
            ["python3", "-m", "unittest", "discover", "-s", "scripts/acceptance/native/tests",
             "-t", "scripts", "-p", "test_aggregate.py", "-k",
             "test_public_option_docs_cover_ccr_required_model_and_effort", "-v"],
        ])
        self.assertNotIn("scripts/tooling/install.sh", result.stdout)
        self.assertNotIn("acceptance/native/aggregate.sh", result.stdout)

    def test_check_invokes_race_target_once(self):
        root = Path(__file__).resolve().parents[3]
        result = subprocess.run(
            ["make", "--no-print-directory", "-n", "check"], cwd=root,
            capture_output=True, text=True, timeout=20, check=False)
        self.assertEqual(result.returncode, 0, result.stderr)
        # The recipe's platform-specific package coverage and failure handling
        # are exercised by tooling/build.sh with recording tool stubs.
        invocations = [line for line in result.stdout.splitlines()
                       if line.endswith("make test-race")]
        self.assertEqual(len(invocations), 1, invocations)


if __name__ == "__main__":
    unittest.main()
