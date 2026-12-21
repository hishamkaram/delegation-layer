"""Byte-preserving receipts for finite private-CLI capture fixtures."""

import hashlib
import io
import json
import os
from pathlib import Path
import select
import signal
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import Mock, patch


repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.private_cli import commands as private_cli_commands

from scripts.acceptance.private_cli import capture as capture
from scripts.acceptance.testing.resources import DirectoryPinOwner


def exception_capture_paths(error: BaseException, field: str) -> tuple[str, str]:
    """Check the two exact paths attached to a private-control exception."""
    paths: object = getattr(error, field, None)
    if not isinstance(paths, tuple) or len(paths) != 2:
        raise AssertionError(f"exception {field} must name both capture files")
    stdout, stderr = paths
    if not isinstance(stdout, str) or not isinstance(stderr, str):
        raise AssertionError(f"exception {field} must contain path strings")
    return stdout, stderr


class PrivateCaptureTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="delegate-capture-test-", delete=False)
        self._retain = False
        self.addCleanup(self._dispose, temporary.cleanup)
        self.root = Path(temporary.name)
        self.capture_owner = DirectoryPinOwner(self)
        self.capture_root = self.capture_owner.create(
            "private capture root", self.root / "capture-root", self.root,
        )
        self.addCleanup(self._dispose, self.capture_owner.rollback)
        self.receipt = self.root / "invocation.json"
        self.environment = os.environ.copy()

    def _dispose(self, cleanup):
        if not self._retain:
            cleanup()

    @staticmethod
    def child_args(stdout, stderr, code=0):
        return ["-c", (
            "import os, sys\n"
            f"os.write(1, {stdout!r})\n"
            f"os.write(2, {stderr!r})\n"
            f"sys.exit({code})\n"
        )]

    def read_receipt(self):
        return json.loads(self.receipt.read_text(encoding="utf-8"))

    def assert_error_receipt(self, args, error, stdout, stderr, code):
        receipt = self.read_receipt()
        self.assertEqual(receipt["arguments"], args)
        self.assertEqual(receipt["exit_code"], code)
        self.assertEqual(receipt["invocation_error"], str(error))
        self.assertEqual(receipt["failure_class"], "invocation_error")
        for name, raw in (("stdout", stdout), ("stderr", stderr)):
            self.assertEqual(receipt[f"{name}_bytes"], len(raw))
            self.assertEqual(receipt[f"{name}_sha256"], hashlib.sha256(raw).hexdigest())
            self.assertEqual(receipt[f"{name}_tail"], capture.output_tail(raw))
            self.assertNotIn(name, receipt)
            self.assertNotIn(f"raw_{name}_base64", receipt)

    def test_capture_returns_exact_bytes_and_exit_code(self):
        stdout = b'{"value":"\xff"}\n\x00'
        stderr = b"diagnostic\x80\r\n"
        command = [sys.executable, *self.child_args(stdout, stderr, code=7)]
        result = capture.run_captured_command(
            command, self.environment, timeout=3, capture_root=self.capture_root,
        )
        self.assertEqual(result.args, command)
        self.assertEqual(result.returncode, 7)
        self.assertIsInstance(result.stdout, bytes)
        self.assertIsInstance(result.stderr, bytes)
        self.assertEqual(result.stdout, stdout)
        self.assertEqual(result.stderr, stderr)
        self.assertEqual(
            len(tuple(self.capture_root.directory.iterdir())), 2,
            "capture streams remain owned until the acceptance root is cleaned up",
        )

    def test_invalid_utf8_in_either_stream_saves_both_raw_streams(self):
        valid_stdout = '{"message":"café"}\n'.encode("utf-8")
        valid_stderr = "warning: café\n".encode("utf-8")
        for name, stdout, stderr, code in (
            ("stdout", b'{"message":"\xff"}\n', valid_stderr, 0),
            ("stderr", valid_stdout, b"warning: \xfe\n", 7),
            ("both", b'{"message":"\xff"}\n', b"warning: \xfe\n", 2),
        ):
            with self.subTest(stream=name):
                args = self.child_args(stdout, stderr, code)
                with self.assertRaises(UnicodeDecodeError) as raised:
                    private_cli_commands.run_json(
                        sys.executable, self.environment, args, timeout=3,
                        receipt=self.receipt, capture_root=self.capture_root,
                    )
                self.assertEqual(
                    raised.exception.object, stderr if name == "stderr" else stdout,
                )
                self.assert_error_receipt(args, raised.exception, stdout, stderr, code)

    def test_timeout_preserves_partial_utf8_and_timeout_exception(self):
        stdout = b'{"message":"unfinished \xe2\x82'
        stderr = b"unfinished diagnostic \xf0\x9f"
        ready_read, ready_write = os.pipe()
        self.addCleanup(os.close, ready_read)
        self.addCleanup(os.close, ready_write)
        args = ["-c", (
            "import os, time\n"
            f"os.write(1, {stdout!r})\n"
            f"os.write(2, {stderr!r})\n"
            f"os.write({ready_write}, b'R')\n"
            f"os.close({ready_write})\n"
            "time.sleep(30)\n"
        )]
        real_popen = subprocess.Popen
        children = []

        def start_after_output(*command, **options):
            process = real_popen(*command, **options, pass_fds=(ready_write,))
            children.append(process)
            self.addCleanup(self.reap_child, process)
            # Start the fault timeout only after both output writes complete.
            # The generous setup bound is independent of the short wait fault.
            readable, _, _ = select.select([ready_read], [], [], 10)
            self.assertEqual(readable, [ready_read], "child did not emit its output")
            self.assertEqual(os.read(ready_read, 1), b"R")
            return process

        timeout = 0.25
        with patch.object(capture.subprocess, "Popen", side_effect=start_after_output):
            with self.assertRaises(subprocess.TimeoutExpired) as raised:
                private_cli_commands.run_json(
                    sys.executable, self.environment, args, timeout=timeout,
                    receipt=self.receipt, capture_root=self.capture_root,
                )
        error = raised.exception
        self.assertEqual(error.cmd, [sys.executable, *args])
        self.assertEqual(error.timeout, timeout)
        self.assertEqual(error.output, stdout)
        self.assertEqual(error.stderr, stderr)
        self.assert_error_receipt(args, error, stdout, stderr, None)
        self.assertEqual(len(children), 1)
        self.assertEqual(children[0].returncode, -signal.SIGKILL, "run_json asks for no stack dump by default")
        # The raised timeout names the direct child and the exact capture files of this call.
        self.assertEqual(getattr(error, "process_pid", None), children[0].pid)
        self.assertEqual([Path(path).read_bytes() for path in getattr(error, "capture_paths", ())], [stdout, stderr])
        self.assertEqual(set(exception_capture_paths(error, "capture_paths")), {str(path) for path in self.capture_root.directory.iterdir()})
        self.assertFalse(hasattr(error, "retained_capture_paths"))
        receipt = self.read_receipt()
        self.assertEqual(receipt["command"], [sys.executable, *args])
        self.assertEqual(receipt["direct_process"], {"pid": children[0].pid, "provenance": "subprocess.Popen.pid"})
        self.assertEqual(receipt["capture_paths"], list(exception_capture_paths(error, "capture_paths")))
        self.assertNotIn("capture_failure", receipt)

    def test_timeout_requests_a_stack_dump_into_the_captured_stderr_before_the_reap(self):
        """A timed-out Delegate command gets SIGQUIT first; what it writes in answer is in the raised stderr."""
        error, child = self.time_out_dump_handler(dump_stacks=True)
        self.assertEqual(error.stderr, b"SIGQUIT: quit\ngoroutine 1 [select]:\n")
        self.assertEqual(child.returncode, 2, "the dump handler, not the forced reap, ended the child")

    def test_an_interrupted_stack_request_still_kills_and_waits_for_the_child(self):
        events = []

        class InterruptedProcess:
            args = ["delegate"]
            pid = 4545
            returncode = None

            def poll(self):
                events.append("poll")
                return self.returncode

            def send_signal(self, number):
                events.append(("signal", number))
                raise KeyboardInterrupt

            def kill(self):
                events.append("kill")
                self.returncode = -9

        with patch.object(capture.subprocess, "Popen", return_value=InterruptedProcess()):
            with self.assertRaises(KeyboardInterrupt):
                capture.run_captured_command(["delegate"], self.environment, timeout=0,
                                             capture_root=self.capture_root, dump_stacks=True)
        signalled = events.index(("signal", signal.SIGQUIT))
        killed = events.index("kill")
        self.assertLess(signalled, killed)
        self.assertIn("poll", events[killed + 1:], "the bounded reap wait did not run after the kill")

    def test_timeout_without_a_dump_request_only_force_reaps(self):
        """Other control and fixture children keep the plain forced reap: no SIGQUIT reaches them."""
        error, child = self.time_out_dump_handler(dump_stacks=False)
        self.assertEqual(error.stderr, b"")
        self.assertEqual(child.returncode, -signal.SIGKILL)

    def time_out_dump_handler(self, *, dump_stacks):
        """Time out a real child whose SIGQUIT handler writes a dump-shaped stderr and exits 2."""
        ready_read, ready_write = os.pipe()
        self.addCleanup(os.close, ready_read)
        self.addCleanup(os.close, ready_write)
        args = ["-c", (
            "import os, signal, sys, time\n"
            "def dump(_number, _frame):\n"
            "    os.write(2, b'SIGQUIT: quit\\ngoroutine 1 [select]:\\n')\n"
            "    os._exit(2)\n"
            "signal.signal(signal.SIGQUIT, dump)\n"
            f"os.write({ready_write}, b'R')\n"
            "time.sleep(30)\n"
        )]
        real_popen = subprocess.Popen
        children = []

        def start_when_ready(*command, **options):
            process = real_popen(*command, **options, pass_fds=(ready_write,))
            children.append(process)
            self.addCleanup(self.reap_child, process)
            readable, _, _ = select.select([ready_read], [], [], 10)
            self.assertEqual(readable, [ready_read], "child did not install its handler")
            self.assertEqual(os.read(ready_read, 1), b"R")
            return process

        with patch.object(capture.subprocess, "Popen", side_effect=start_when_ready):
            with self.assertRaises(subprocess.TimeoutExpired) as raised:
                capture.run_captured_command(
                    [sys.executable, *args], self.environment, 0.25, capture_root=self.capture_root,
                    dump_stacks=dump_stacks,
                )
        self.assertEqual(len(children), 1)
        return raised.exception, children[0]

    def reap_child(self, process):
        # The two timed control fixtures exit naturally after 30 seconds if a
        # setup assertion fails before the command owner can observe them.
        try:
            process.wait(timeout=35)
        except (OSError, subprocess.TimeoutExpired) as error:
            self._retain = True
            raise RuntimeError(f"fixture wait unverified, retained {self.root}") from error

    def test_failed_spawn_saves_empty_streams_before_raising(self):
        missing = self.root / "missing-delegate"
        args = ["status", "--json"]
        with self.assertRaises(FileNotFoundError) as raised:
            private_cli_commands.run_json(
                missing, self.environment, args, timeout=3, receipt=self.receipt,
                capture_root=self.capture_root,
            )
        self.assertEqual(raised.exception.filename, str(missing))
        self.assert_error_receipt(args, raised.exception, b"", b"", None)
        # No process started, so the receipt names none and no capture mapping.
        for field in ("direct_process", "capture_paths", "command"):
            self.assertNotIn(field, self.read_receipt())

    def test_prelaunch_deadline_refusal_records_no_process(self):
        args = ["status", "--json"]
        with patch.object(capture.subprocess, "Popen") as spawn, \
                self.assertRaisesRegex(TimeoutError, "expired before launch"):
            private_cli_commands.run_json(
                sys.executable, self.environment, args, timeout=None, deadline=0.0,
                receipt=self.receipt, capture_root=self.capture_root,
            )
        spawn.assert_not_called()
        receipt = self.read_receipt()
        for field in ("direct_process", "capture_paths", "command"):
            self.assertNotIn(field, receipt)
        self.assertEqual(tuple(self.capture_root.directory.iterdir()), ())

    def test_normal_json_and_exit_policy_keep_existing_receipts(self):
        document = {"message": "café", "count": 3, "complete": True}
        stdout = (json.dumps(document, ensure_ascii=False) + "\n").encode("utf-8")
        stderr = "diagnostic: café\n".encode("utf-8")
        for code, expected in ((0, (0,)), (2, (0, 2)), (7, (0,))):
            with self.subTest(exit_code=code):
                args = self.child_args(stdout, stderr, code)
                if code in expected:
                    result = private_cli_commands.run_json(
                        sys.executable, self.environment, args, expected=expected,
                        timeout=3, receipt=self.receipt, capture_root=self.capture_root,
                    )
                    self.assertEqual(result, document)
                else:
                    with self.assertRaisesRegex(RuntimeError, "exit=7"):
                        private_cli_commands.run_json(
                            sys.executable, self.environment, args, expected=expected,
                            timeout=3, receipt=self.receipt, capture_root=self.capture_root,
                        )
                expected_receipt = {
                    "arguments": args, "exit_code": code,
                    "stdout_bytes": len(stdout),
                    "stdout_sha256": hashlib.sha256(stdout).hexdigest(),
                    "stderr_bytes": len(stderr),
                    "stderr_sha256": hashlib.sha256(stderr).hexdigest(),
                }
                if code != 0:
                    expected_receipt.update({
                        "failure_class": "nonzero_exit",
                        "stdout_tail": capture.output_tail(stdout),
                        "stderr_tail": capture.output_tail(stderr),
                    })
                self.assertEqual(self.read_receipt(), expected_receipt)

    def test_post_start_error_reaps_direct_control_child_and_retains_capture(self):
        class FailingPollProcess:
            args = ["private-control"]

            def __init__(self):
                self.poll_calls = 0
                self.killed = False
                self.returncode = None

            def poll(self):
                self.poll_calls += 1
                if self.poll_calls == 1:
                    raise OSError("wait failed")
                return self.returncode

            def kill(self):
                self.killed = True
                self.returncode = -9

        process = FailingPollProcess()
        with patch.object(capture.subprocess, "Popen", return_value=process):
            with self.assertRaisesRegex(OSError, "wait failed"):
                capture.run_captured_command(
                    ["private-control"], self.environment, timeout=3,
                    capture_root=self.capture_root,
                )
        self.assertTrue(process.killed)
        self.assertIsNotNone(process.returncode)
        self.assertEqual(len(tuple(self.capture_root.directory.iterdir())), 2)

    def test_failed_file_close_waits_for_natural_exit_under_the_original_deadline(self):
        for budget, deadline in ((5, None), (None, 105.0)):
            clock = [100.0]
            events = []
            primary = OSError("writer failure")

            class Writer:
                def __init__(self, label):
                    self.label = label

                def __enter__(self):
                    return self

                def __exit__(self, *args):
                    events.append(self.label)
                    if self.label == "stderr":
                        clock[0] += 2
                        raise primary

            child = Mock(args=["private-control"], returncode=None)
            child.poll.return_value = None
            child.kill.side_effect = lambda: events.append("kill")

            def finished(process, timeout, _description):
                events.append(("wait", timeout))
                process.returncode = 23
                return 23

            with (
                self.subTest(timeout=budget, deadline=deadline),
                patch.object(capture.time, "monotonic", side_effect=lambda: clock[0]),
                patch.object(capture, "_open_capture_writer", side_effect=[Writer("stdout"), Writer("stderr")]),
                patch.object(capture.subprocess, "Popen", return_value=child),
                patch.object(capture, "_wait_private_control_process", side_effect=finished),
            ):
                with self.assertRaises(OSError) as caught:
                    capture.run_captured_command(
                        ["private-control"], self.environment, budget, deadline=deadline,
                        capture_root=self.capture_root, dump_stacks=True,
                    )
                self.assertIs(caught.exception, primary)
                self.assertEqual(events, ["stderr", "stdout", ("wait", 3)])
                self.assertEqual(child.returncode, 23)
                child.send_signal.assert_not_called()
                child.kill.assert_not_called()

    def test_interruption_establishing_the_relative_budget_does_not_abandon_the_child(self):
        child = Mock(args=["private-control"], returncode=None)
        interrupt = KeyboardInterrupt()
        clock = Mock(side_effect=[interrupt, 100, 100])

        def finish(process, _remaining, _description):
            process.returncode = 0
            return 0

        with (
            patch.object(capture.subprocess, "Popen", return_value=child),
            patch.object(capture.time, "monotonic", clock),
            patch.object(capture, "_wait_private_control_process", side_effect=finish) as waited,
            self.assertRaises(KeyboardInterrupt) as caught,
        ):
            capture.run_captured_command(["private-control"], self.environment, 4, capture_root=self.capture_root)
        self.assertIs(caught.exception, interrupt)
        child.kill.assert_not_called()
        child.send_signal.assert_not_called()
        waited.assert_called_once()
        self.assertEqual(waited.call_args.args[:2], (child, 4))
        self.assertEqual(child.returncode, 0)

    def test_writer_close_error_after_spawn_reaps_direct_control_child(self):
        class CloseFailingWriter:
            def __enter__(self):
                return self

            def __exit__(self, _exc_type, _exc_value, _traceback):
                raise OSError("capture writer close failed")

        class ReapableProcess:
            args = ["private-control"]

            def __init__(self):
                self.killed = False
                self.returncode = None

            def poll(self):
                return self.returncode

            def kill(self):
                self.killed = True
                self.returncode = -9

        process = ReapableProcess()
        with patch.object(
                capture, "_open_capture_writer",
                side_effect=[CloseFailingWriter(), CloseFailingWriter()],
        ), patch.object(capture.subprocess, "Popen", return_value=process):
            with self.assertRaisesRegex(OSError, "capture writer close failed"):
                capture.run_captured_command(
                    ["private-control"], self.environment, timeout=3,
                    capture_root=self.capture_root,
                )
        self.assertTrue(process.killed)
        self.assertEqual(process.returncode, -9)

    @staticmethod
    def open_fd_count():
        for path in (Path("/dev/fd"), Path("/proc/self/fd")):
            if path.is_dir():
                return len(tuple(path.iterdir()))
        raise unittest.SkipTest("the platform does not expose an fd directory")

    def test_capture_writer_constructor_failure_does_not_leak_descriptor(self):
        before = self.open_fd_count()
        with patch.object(io, "open", side_effect=OSError("capture constructor failed")):
            with self.assertRaisesRegex(OSError, "capture constructor failed"):
                capture._open_capture_writer(self.capture_root, "constructor-failure.stdout")
        self.assertEqual(self.open_fd_count(), before)

    def test_timeout_primary_survives_capture_read_failure_with_receipt_cause(self):
        class TimedOutProcess:
            pid = 4242

            def __init__(self, args):
                self.args = args
                self.killed = False
                self.returncode = None
                self.signals = []

            def poll(self):
                return self.returncode

            def send_signal(self, number):
                # Models a command that ignores the stack-dump request.
                self.signals.append(number)

            def kill(self):
                self.killed = True
                self.returncode = -9

        args = ["status", "--json"]
        process = TimedOutProcess([sys.executable, *args])
        with patch.object(capture.subprocess, "Popen", return_value=process), \
                patch.object(capture, "STACK_DUMP_GRACE_SECONDS", 0.05), \
                patch.object(
                    capture, "_read_capture",
                    side_effect=OSError("capture read failed"),
                ):
            with self.assertRaises(subprocess.TimeoutExpired) as raised:
                private_cli_commands.run_json(
                    sys.executable, self.environment, args, timeout=0,
                    receipt=self.receipt, capture_root=self.capture_root, dump_stacks=True,
                )

        error = raised.exception
        self.assertEqual(process.signals, [signal.SIGQUIT])
        self.assertTrue(process.killed)
        self.assertEqual(process.returncode, -9)
        self.assertIsInstance(error.__cause__, OSError)
        self.assertEqual(str(error.__cause__), "capture read failed")
        evidence = self.read_receipt()
        self.assertEqual(evidence["invocation_error"], str(error))
        self.assertEqual(evidence["stdout_bytes"], 0)
        self.assertEqual(evidence["stderr_bytes"], 0)
        capture_failure = evidence["capture_failure"]
        self.assertEqual(capture_failure["cause"], {
            "type": "OSError", "message": "capture read failed",
        })
        self.assertEqual(
            set(capture_failure["retained_paths"]),
            {str(path) for path in self.capture_root.directory.iterdir()},
        )
        self.assertEqual(getattr(error, "process_pid", None), process.pid)
        self.assertEqual(getattr(error, "capture_paths", None), exception_capture_paths(error, "retained_capture_paths"))
        self.assertEqual(evidence["direct_process"], {"pid": process.pid, "provenance": "subprocess.Popen.pid"})
        self.assertEqual(evidence["capture_paths"], capture_failure["retained_paths"])
        self.assertEqual(evidence["command"], [sys.executable, *args])

    def test_unreaped_cleanup_reports_primary_error_and_retained_capture(self):
        class UnreapedProcess:
            args = ["private-control"]
            pid = 4343
            returncode = None

            def poll(self):
                return None

            def kill(self):
                pass

        process = UnreapedProcess()
        with patch.object(capture.subprocess, "Popen", return_value=process):
            with self.assertRaisesRegex(
                    RuntimeError, "cleanup failed.*retained capture files",
            ) as raised:
                capture.run_captured_command(
                    ["private-control"], self.environment, timeout=0,
                    capture_root=self.capture_root,
                )
        self.assertIsInstance(raised.exception.__cause__, subprocess.TimeoutExpired)
        self.assertEqual(getattr(raised.exception.__cause__, "process_pid", None), process.pid)
        message = str(raised.exception)
        for path in self.capture_root.directory.iterdir():
            self.assertIn(str(path), message)
        self.assertEqual(len(tuple(self.capture_root.directory.iterdir())), 2)

    def test_replaced_capture_root_is_rejected_before_control_spawn(self):
        original = self.capture_root.directory
        moved = self.root / "moved-capture-root"
        original.rename(moved)
        original.mkdir(mode=0o700)
        try:
            with patch.object(capture.subprocess, "Popen") as spawn:
                with self.assertRaisesRegex(RuntimeError, "owned directory was replaced"):
                    capture.run_captured_command(
                        ["private-control"], self.environment, timeout=3,
                        capture_root=self.capture_root,
                    )
            spawn.assert_not_called()
        finally:
            original.rmdir()
            moved.rename(original)


if __name__ == "__main__":
    unittest.main()
