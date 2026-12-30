"""What the parallel runner shows and ends when a module does not finish by itself."""

import contextlib
import io
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import patch

from scripts.parallel_tests import execution

STUCK = """import os, pathlib, time, unittest

class T(unittest.TestCase):
    def test_stuck_here(self):
        pathlib.Path("new").write_text(str(os.getpid()))
        pathlib.Path("new").rename("stuck")
        os.close(2)  # The module must end, and say why, without the standard descriptor.
        time.sleep(120)
"""

# A runner that dies where it stands: no cleanup of its own runs.
DYING_RUNNER = """import os, time
from pathlib import Path
from scripts.parallel_tests import execution

pause = time.sleep

def die_when_stuck(seconds):
    if os.path.exists("stuck"):
        os._exit(9)
    pause(seconds)

execution.time.sleep = die_when_stuck
execution.run_modules(["scripts.test_stuck"], Path.cwd(), 1, 600)
"""


class UnfinishedModuleTests(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        (self.root / "scripts").mkdir()
        (self.root / "scripts/__init__.py").touch()
        shutil.copytree(Path(execution.__file__).parent, self.root / "scripts/parallel_tests",
                        ignore=shutil.ignore_patterns("tests", "__pycache__"))
        (self.root / "scripts/test_stuck.py").write_text(STUCK, encoding="utf-8")
        self.output = io.StringIO()
        self.pause = execution.time.sleep

    def run_until(self, reached, interruption: BaseException, report_seconds: float) -> str:
        """Run the stuck module, and interrupt the runner one time, when ``reached`` first holds."""
        interruptions = [interruption]

        def pause(seconds: float) -> None:
            if interruptions and reached():
                raise interruptions.pop()
            self.pause(seconds)

        with (patch.object(execution.time, "sleep", pause), patch.object(execution, "STOP_SECONDS", 0.5),
              contextlib.redirect_stdout(self.output), self.assertRaises(type(interruption))):
            execution.run_modules(["scripts.test_stuck", "scripts.never_started"], self.root, 1, report_seconds)
        return self.output.getvalue()

    def test_an_interrupted_run_names_the_stuck_test_and_leaves_nothing_running(self):
        for interruption in (KeyboardInterrupt(), SystemExit(143)):
            with self.subTest(type(interruption).__name__):
                shown = self.run_until((self.root / "stuck").exists, interruption, 600)
                self.assertIn("test_stuck_here (scripts.test_stuck.T.test_stuck_here)", shown)
                self.assertIn("This module ended itself", shown)
                self.assertIn("END scripts.test_stuck: STOPPED", shown)
                self.assertNotIn("never_started", shown)
                process = int((self.root / "stuck").read_text(encoding="utf-8"))
                with self.assertRaises(ProcessLookupError):
                    os.kill(process, 0)
                (self.root / "stuck").unlink()

    def test_a_module_ends_when_its_runner_dies_without_cleaning_up(self):
        runner = subprocess.run([sys.executable, "-c", DYING_RUNNER], cwd=self.root, stdin=subprocess.DEVNULL,
                                capture_output=True, text=True, timeout=60)
        self.assertEqual(runner.returncode, 9, runner.stderr)
        process = int((self.root / "stuck").read_text(encoding="utf-8"))
        deadline = time.monotonic() + 60
        with self.assertRaises(ProcessLookupError):
            while time.monotonic() < deadline:
                os.kill(process, 0)
                self.pause(0.02)

    def test_a_module_that_keeps_running_is_shown_before_it_ends(self):
        named = re.compile(r"^STILL RUNNING scripts\.test_stuck after \d+s; its last output:\ntest_stuck_here ", re.MULTILINE)
        shown = self.run_until(lambda: named.search(self.output.getvalue()), KeyboardInterrupt(), 0.1)
        self.assertRegex(shown[:shown.index("END scripts.test_stuck")], named)

    def test_a_long_report_still_names_the_test_that_is_running(self):
        noise = [f"retry ({number})" for number in range(40)]
        shown = execution._recent("\n".join(["test_done (m.T.test_done) ... ok", "test_now (m.T.test_now) ... ", *noise]))
        self.assertEqual(shown.splitlines(), ["test_now (m.T.test_now) ... ", "...", *noise[-20:]])
        self.assertEqual(execution._recent("test_now (m.T.test_now) ... \nline"), "test_now (m.T.test_now) ... \nline")


if __name__ == "__main__":
    unittest.main()
