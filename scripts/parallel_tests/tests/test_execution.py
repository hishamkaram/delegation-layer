"""What the parallel runner shows and ends when a module does not finish by itself."""

import contextlib
import io
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from scripts.parallel_tests import execution

STUCK = """import os, pathlib, time, unittest

class T(unittest.TestCase):
    def test_stuck_here(self):
        pathlib.Path("new").write_text(str(os.getpid()))
        pathlib.Path("new").rename("stuck")
        time.sleep(120)
"""


class UnfinishedModuleTests(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        (self.root / "scripts").mkdir()
        (self.root / "scripts/__init__.py").touch()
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
                self.assertIn("END scripts.test_stuck: STOPPED", shown)
                self.assertNotIn("never_started", shown)
                process = int((self.root / "stuck").read_text(encoding="utf-8"))
                with self.assertRaises(ProcessLookupError):
                    os.kill(process, 0)
                (self.root / "stuck").unlink()

    def test_a_module_that_keeps_running_is_shown_before_it_ends(self):
        shown = self.run_until(lambda: self.output.getvalue().count("STILL RUNNING") > 1 and (self.root / "stuck").exists(),
                               KeyboardInterrupt(), 0.5)
        before_the_end = shown[:shown.index("END scripts.test_stuck")]
        self.assertIn("STILL RUNNING scripts.test_stuck after 1s; its last output:\ntest_stuck_here", before_the_end)


if __name__ == "__main__":
    unittest.main()
