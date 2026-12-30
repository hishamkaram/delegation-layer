"""A pinned install survives a short network failure and still reports a lasting one."""

import os
from pathlib import Path
import subprocess
import tempfile
import unittest


RETRY = Path(__file__).resolve().parents[4] / "scripts/tooling/retry.sh"


class InstallRetryTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="install-retry-unit-")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.program("sleep", 'echo "$1" >>"$RECORD/sleeps"')
        self.program("installer", 'echo "$*" >>"$RECORD/calls"\n'
                                  '[ "$(wc -l <"$RECORD/calls")" -gt "$FAILURES" ] || exit "$CODE"')

    def program(self, name: str, body: str) -> None:
        path = self.root / name
        path.write_text(f"#!/bin/sh\n{body}\n")
        path.chmod(0o755)

    def lines(self, name: str) -> list[str]:
        path = self.root / name
        return path.read_text().splitlines() if path.exists() else []

    def install(self, *arguments: str, failures: int, code: int = 1) -> subprocess.CompletedProcess[str]:
        environment = {**os.environ, "PATH": f"{self.root}{os.pathsep}{os.environ['PATH']}",
                       "RECORD": str(self.root), "FAILURES": str(failures), "CODE": str(code)}
        return subprocess.run([str(RETRY), *arguments], env=environment, capture_output=True,
                              text=True, check=False, timeout=60)

    def test_an_install_that_fails_twice_succeeds_with_the_same_arguments(self):
        result = self.install("installer", "one", "two words", failures=2)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.lines("calls"), ["one two words"] * 3)
        self.assertEqual(self.lines("sleeps"), ["5", "10"])
        self.assertEqual(result.stderr.count("trying again"), 2)

    def test_a_lasting_failure_keeps_its_exit_code(self):
        result = self.install("installer", failures=9, code=7)
        self.assertEqual((result.returncode, len(self.lines("calls"))), (7, 3))
        self.assertIn("installer failed 3 times (last exit 7)", result.stderr)

    def test_a_success_a_missing_command_and_a_signal_run_once(self):
        self.assertEqual(self.install("installer", failures=0).returncode, 0)
        self.assertEqual(self.install("missing-installer", failures=0).returncode, 127)
        self.assertEqual(self.install("sh", "-c", "kill -TERM $$", failures=0).returncode, 143)
        self.assertEqual((len(self.lines("calls")), self.lines("sleeps")), (1, []))

    def test_no_command_is_a_usage_error(self):
        self.assertEqual(self.install(failures=0).returncode, 2)


if __name__ == "__main__":
    unittest.main()
