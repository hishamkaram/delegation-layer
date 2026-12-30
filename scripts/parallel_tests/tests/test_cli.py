"""The parallel runner over small real test trees."""

import contextlib
import io
from pathlib import Path
import os
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import unittest

from unittest.mock import patch

from scripts.parallel_tests import cli

PACKAGE = Path(__file__).resolve().parents[1]
PASSING = "import unittest\n\nclass T(unittest.TestCase):\n    def test_it(self):\n        print('ran', __name__)\n"


class ParallelTestsCommandTests(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        shutil.copytree(PACKAGE, self.root / "scripts/parallel_tests", ignore=shutil.ignore_patterns("tests", "__pycache__"))

    def write(self, name: str, source: str = PASSING) -> str:
        path = self.root / "scripts" / name / "test_case.py"
        path.parent.mkdir(parents=True)
        (path.parent / "__init__.py").touch()
        path.write_text(source, encoding="utf-8")
        return f"scripts.{name}.test_case"

    def run_cli(self, *arguments: str) -> subprocess.CompletedProcess[str]:
        return subprocess.run([sys.executable, "scripts/parallel_tests/cli.py", *arguments], cwd=self.root, text=True,
                              capture_output=True, check=False, timeout=60,
                              env={"PATH": os.environ["PATH"], "HOME": str(self.root), "PYTHONDONTWRITEBYTECODE": "1"})

    def test_every_module_runs_once_with_its_output_kept_together(self):
        modules = [self.write(name) for name in ("alpha", "beta", "gamma")]
        result = self.run_cli("--workers", "3")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        for module in modules:
            self.assertEqual(result.stdout.count(f"ran {module}\n"), 1)
            block = result.stdout[:result.stdout.index(f"END {module}: ok")].rpartition("END ")[2]
            self.assertIn(f"ran {module}\n", block)
        self.assertIn("3 test modules, 0 failed, 3 at a time", result.stdout)

    def test_modules_overlap(self):
        # Each module waits for the other's file, so only an overlapping run can pass.
        for own, other in (("alpha", "beta"), ("beta", "alpha")):
            self.write(own, "import pathlib, time, unittest\n\nclass T(unittest.TestCase):\n    def test_it(self):\n"
                            f"        pathlib.Path('{own}').touch()\n        end = time.monotonic() + 30\n"
                            f"        while not pathlib.Path('{other}').exists():\n"
                            "            self.assertLess(time.monotonic(), end)\n            time.sleep(0.01)\n")
        self.assertEqual(self.run_cli("--workers", "2").returncode, 0)

    def test_any_unsuccessful_module_fails_the_run_and_is_named(self):
        self.write("fine")
        broken = {
            "failing": PASSING.replace("print('ran', __name__)", "self.fail('expected')"),
            "crashing": PASSING.replace("print('ran', __name__)", "__import__('os')._exit(0 + 7)"),
        }
        modules = [self.write(name, source) for name, source in broken.items()]
        result = self.run_cli()
        self.assertEqual(result.returncode, 1)
        for module in modules:
            self.assertIn(f"FAILED {module}; repeat with: python3 -m unittest -v {module}", result.stdout)
        self.assertIn("3 test modules, 2 failed", result.stdout)

    def test_a_module_that_discovery_cannot_run_fails_before_any_test(self):
        for name, source in {"unimportable": "import missing_module\n",
                             "skipping": "import unittest\n\nraise unittest.SkipTest('whole module')\n"}.items():
            with self.subTest(name):
                self.write(f"{name}_neighbour")
                self.write(name, source)
                result = self.run_cli()
                self.assertEqual(result.returncode, 1)
                self.assertIn("Python test discovery failed", result.stderr)
                self.assertNotIn("START", result.stdout)
                shutil.rmtree(self.root / "scripts" / name)

    def test_no_tests_is_a_failure(self):
        self.assertEqual(self.run_cli().returncode, 1)

    def test_a_process_left_behind_does_not_hold_the_run(self):
        # It ends once the test says so, or once this tree is gone.
        self.write("leaving", "import pathlib, subprocess, unittest\n\nclass T(unittest.TestCase):\n"
                              "    def test_it(self):\n        process = subprocess.Popen(\n"
                              "            ['sh', '-c', 'while [ -e scripts ] && [ ! -e finish ]; do sleep 0.05; done'])\n"
                              "        pathlib.Path('left').write_text(str(process.pid))\n")
        self.assertEqual(self.run_cli().returncode, 0)
        left = int((self.root / "left").read_text(encoding="utf-8"))
        os.kill(left, 0)  # Still running, so the command did not wait for it.
        (self.root / "finish").touch()
        deadline = time.monotonic() + 60
        with self.assertRaises(ProcessLookupError):
            while time.monotonic() < deadline:
                os.kill(left, 0)
                time.sleep(0.01)

    def test_list_names_the_modules_without_running_them(self):
        modules = [self.write(name) for name in ("alpha", "beta")]
        result = self.run_cli("--list")
        self.assertEqual((result.returncode, result.stdout.splitlines()), (0, modules))

    def keep_signal_handlers(self) -> None:
        for number in (signal.SIGINT, signal.SIGTERM):
            self.addCleanup(signal.signal, number, signal.getsignal(number))

    def test_modules_run_with_both_interruptions_handled(self):
        self.keep_signal_handlers()
        handled = []

        def run_modules(*_arguments):
            handled.extend(signal.getsignal(number) for number in (signal.SIGINT, signal.SIGTERM))
            return []

        with (patch.object(sys, "argv", ["cli.py"]), patch.object(cli, "discover", return_value=["scripts.test_one"]),
              patch.object(cli, "run_modules", run_modules), contextlib.redirect_stdout(io.StringIO())):
            self.assertEqual(cli.main(), 0)
        self.assertEqual(handled, [cli._interrupted, cli._interrupted])

    def test_a_second_interruption_cannot_cut_the_first_one_short(self):
        self.keep_signal_handlers()
        for number, raised in ((signal.SIGINT, KeyboardInterrupt), (signal.SIGTERM, SystemExit)):
            with self.subTest(number), self.assertRaises(raised):
                cli._interrupted(number, None)
            self.assertEqual({signal.getsignal(signal.SIGINT), signal.getsignal(signal.SIGTERM)}, {signal.SIG_IGN})
            signal.signal(signal.SIGINT, signal.SIG_DFL)
            signal.signal(signal.SIGTERM, signal.SIG_DFL)


if __name__ == "__main__":
    unittest.main()
