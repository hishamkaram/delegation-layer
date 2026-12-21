"""Require native interruptions, exact once-only finalization and default-on-exec behavior."""

import json
import select
import signal
import unittest

from scripts.acceptance.private_cli.tests.interruption import channel


class DriverSignalTests(unittest.TestCase):
    def test_first_signal_during_cleanup_finishes_once_and_preserves_primary(self):
        for number in (signal.SIGTERM, signal.SIGINT):
            for scenario in ("ordinary", "refused"):
                phases = ("success-cleanup", "error-cleanup", "outer-cleanup") if scenario == "refused" else (
                    "success-cleanup", "error-cleanup")
                for phase in phases:
                    with self.subTest(signal=number, scenario=scenario, phase=phase), \
                            channel.evidence() as output:
                        with channel.launch(output, phase, scenario) as child:
                            if child.stdout is None:
                                self.fail("owned driver stdout unavailable")
                            self.assertTrue(select.select([child.stdout], [], [], 15)[0], "cleanup readiness timed out")
                            challenge = channel.readiness(child, phase)
                            self.assertEqual(challenge.split()[:2], ["ready", phase])
                            channel.trigger(child, challenge, number.name.removeprefix("SIG"))
                            self.assertEqual(channel.read_status(child), "deferred")
                            stdout, stderr = child.communicate(input="release\n", timeout=30)
                            expected = (1 if phase == "error-cleanup" else
                                        -signal.SIGINT if number == signal.SIGINT else 128 + number)
                            self.assertEqual(child.returncode, expected, stdout + stderr)
                            inner = output.with_suffix(".inner.json") if scenario == "refused" and phase != "outer-cleanup" else output
                            self.assertTrue(inner.is_file(), "first cleanup signal prevented the finalizer's receipt")
                            observed = json.loads(inner.read_text())
                            self.assertEqual(observed["cleanup_count"], 1)
                            self.assertEqual(observed["cleanup_child_exit"], -signal.SIGTERM)
                            self.assertEqual(output.with_suffix(".count").read_text(), "1")
                            self.assertEqual(json.loads(output.read_text())["result"], "FAIL")
                            if phase == "error-cleanup":
                                self.assertEqual(observed["failure"]["exception_type"], "RuntimeError")
                                self.assertIn("fixture-primary-error", stderr)
                            elif scenario == "refused":
                                self.assertEqual(output.with_suffix(".disposed").read_text(), "closed")
                            else:
                                self.assertEqual(observed["failure"]["exception_type"],
                                    "KeyboardInterrupt" if number == signal.SIGINT else "SystemExit")

    def test_native_signals_finalize_and_preserve_initiating_exit(self):
        for number in (signal.SIGTERM, signal.SIGHUP, signal.SIGINT):
            for scenario in ("ordinary", "refused"):
                with self.subTest(signal=number, scenario=scenario), channel.evidence() as output:
                    with channel.launch(output, "body", scenario) as child:
                        self.assertIsNotNone(child.stdout)
                        if child.stdout is None:
                            self.fail("owned driver stdout unavailable")
                        self.assertTrue(select.select([child.stdout], [], [], 15)[0], "driver readiness timed out")
                        challenge = channel.readiness(child, "body")
                        self.assertEqual(challenge.split()[:2], ["ready", "body"])
                        channel.trigger(child, challenge, number.name.removeprefix("SIG"))
                        stdout, stderr = child.communicate(timeout=30)
                        expected = -signal.SIGINT if number == signal.SIGINT else 128 + number
                        self.assertEqual(child.returncode, expected, stdout + stderr)
                        observed = output.with_suffix(".inner.json") if scenario == "refused" else output
                        receipt = json.loads(observed.read_text())
                        self.assertEqual(receipt["result"], "FAIL")
                        self.assertEqual(receipt["initiating_type"],
                                         "KeyboardInterrupt" if number == signal.SIGINT else "SystemExit")
                        self.assertEqual(receipt["cleanup_count"], 1)
                        self.assertEqual(receipt["cleanup_child_exit"], -signal.SIGTERM)
                        self.assertEqual(output.with_suffix(".count").read_text(), "1")
                        self.assertFalse(receipt["success"])
                        self.assertEqual(json.loads(output.read_text())["result"], "FAIL")

    def test_cleanup_child_requires_its_exact_one_shot_trigger(self):
        for refusal in ("eof", "stale", "wrong-role", "wrong-action"):
            with self.subTest(refusal=refusal), channel.evidence() as output:
                with channel.launch(output, "cleanup-child") as child:
                    challenge = channel.readiness(child, "cleanup-child")
                    if refusal == "stale":
                        channel.trigger(child, challenge + "0", "TERM")
                    elif refusal == "wrong-role":
                        channel.trigger(child, challenge.replace("cleanup-child", "body"), "TERM")
                    elif refusal == "wrong-action":
                        channel.trigger(child, challenge, "INT")
                    _, stderr = child.communicate(timeout=10)
                    self.assertGreater(child.returncode, 0)
                    self.assertIn("unconfirmed interruption test trigger", stderr)
