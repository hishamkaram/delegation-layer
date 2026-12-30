"""Protect the lifetime owner from direct Python signal and process-group bypasses."""

from pathlib import Path
from unittest.mock import patch

from scripts.maintainability.ownership import catalog, scan
from scripts.maintainability.ownership.tests.fixture import SourceFixture


class SignalRuleTests(SourceFixture):
    def test_only_control_owner_can_start_and_reap_its_direct_command(self):
        control = catalog.PACKAGE_DIRECTORY / "processes" / "control" / "run.py"
        source = (
            "import subprocess\n"
            "def run_bounded_command():\n"
            "    process = subprocess.Popen(argv)\n"
            "def _kill_wait_bounded_command(process):\n"
            "    process.kill()\n"
        )
        with patch.object(Path, "read_text", return_value=source):
            self.assertEqual(scan.find_violations([control]), ())
            self.assertEqual([v.kind for v in scan.find_violations([catalog.PROCESS_OWNER])],
                             ["direct-signal"])
            self.assertCountEqual(
                [v.kind for v in scan.find_violations([control.with_name("copy.py")])],
                ["direct-process-owner", "direct-signal"])
        with patch.object(Path, "read_text", return_value=(
                "import subprocess\n"
                "def unrelated(process):\n"
                "    extra = subprocess.Popen(argv)\n"
                "    process.kill()\n")):
            self.assertCountEqual([v.kind for v in scan.find_violations([control])],
                                  ["direct-process-owner", "direct-signal"])

    def test_test_runner_ends_only_its_direct_modules_in_one_place(self):
        self.assertNotIn("direct-signal", [v.kind for v in scan.find_violations([catalog.TEST_RUNNER_OWNER])])
        for scope, expression in (("run_modules", "process.kill()"), ("_stop_module", "process.send_signal(2)"),
                                  ("_stop_module", "os.kill(process.pid, 15)"),
                                  ("_stop_module", "os.killpg(process.pid, 15)")):
            source = f"import os\ndef {scope}(process):\n    {expression}\n"
            with self.subTest(source=source), patch.object(Path, "read_text", return_value=source):
                self.assertEqual([v.kind for v in scan.find_violations([catalog.TEST_RUNNER_OWNER])], ["direct-signal"])

    def test_direct_signals_and_process_group_operations_are_rejected(self):
        for source in (
            "import os\nos.kill(pid, 15)",
            "import os as system\nprobe = system.kill\nprobe(pid, number)",
            "from os import kill as send\nsend(pid, 1 - 1)",
            "import os\nos.kill(pid, False)",
            "import os\nos.kill(-pid, 0)",
            "import os\nos.killpg(group, 0)",
            "from os import setpgid\nsetpgid(0, 0)",
            "import os\nos.setsid()",
            "import os\nos.setpgrp()",
            "from signal import pthread_kill as send\nsend(thread, 15)",
            "import signal\nsignal.raise_signal(signal.SIGTERM)",
            "import signal\nsignal.pidfd_send_signal(fd, 9)",
            "process.terminate()",
            "process.send_signal(number)",
            "process.kill()",
            "send = process.send_signal\nsend(number)",
            "import subprocess\nsubprocess.Popen(argv, process_group=0)",
            "argv = [python, '-c', 'import os; os.kill(os.getpid(), 15)']",
        ):
            with self.subTest(source=source):
                self.assertIn("direct-signal", {item.kind for item in self.violations(source)})

    def test_literal_presence_checks_and_handler_installation_send_no_signal(self):
        self.assertEqual(self.violations(
            "import os, signal\nos.kill(pid, 0)\nsignal.signal(signal.SIGINT, handler)\n"), ())

    def test_stimulus_owner_has_no_pid_or_computed_signal_authority(self):
        path = Path(__file__).resolve().parents[4] / "internal/lifetime/testsupport/interruption.py"
        self.assertEqual(catalog.STIMULUS_OWNER, path)
        self.assertEqual(scan.find_violations([path]), ())
        for expression in ("os.kill(target, 15)", "signal.raise_signal(number)", "signal.raise_signal(signal.SIGKILL)"):
            with self.subTest(expression=expression), patch.object(
                    Path, "read_text", return_value=f"import os, signal\ndef receive():\n    {expression}\n"):
                self.assertEqual([v.kind for v in scan.find_violations([path])], ["direct-signal"])
