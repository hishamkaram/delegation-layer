"""Check finalization and status at the native command entry point."""

from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import sys

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.native import cli as entry
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.evidence.files import read_json


class NativeExitTests(unittest.TestCase):
    def test_main_finalizes_the_owned_acceptance_root_before_passing(self):
        # The entry names the expected gate; the Pi control publishes only its own named gate.
        for scenario, gate_name in (([], "acceptance-native"),
                                    (["--scenario", "pi-session-miss"], "acceptance-native-pi-session-miss")):
            with self.subTest(gate=gate_name), tempfile.TemporaryDirectory(
                    prefix="native-main-cleanup-unit-") as directory:
                output = Path(directory) / "evidence"
                output.mkdir()
                calls = []

                class Run:
                    def run(self):
                        calls.append("run")
                        return 0

                    def finalize(self, success, *, blocked=False):
                        calls.append(("finalize", success, blocked))
                        return True

                    def publish_success(self, *, expected_gate):
                        calls.append(("publish", expected_gate))

                with patch.object(entry, "choose_output", return_value=output), \
                        patch.object(entry, "NativeAcceptance", return_value=Run()):
                    code = entry.main([
                        "--provider", "pi:json", "--permission", "read-only",
                        *scenario, "--output", str(output),
                    ])

                self.assertEqual(code, 0)
                self.assertEqual(calls, ["run", ("finalize", True, False), ("publish", gate_name)])

    def test_main_treats_cleanup_failure_as_fatal(self):
        with tempfile.TemporaryDirectory(prefix="native-main-cleanup-failure-unit-") as directory:
            output = Path(directory) / "evidence"
            output.mkdir()

            class Run:
                def run(self):
                    return 0

                def finalize(self, _success, *, blocked=False):
                    return False

                def publish_success(self):
                    raise AssertionError("success was published before cleanup")

            with patch.object(entry, "choose_output", return_value=output), \
                    patch.object(entry, "NativeAcceptance", return_value=Run()):
                self.assertEqual(entry.main([
                    "--provider", "pi:json", "--permission", "read-only",
                    "--output", str(output),
                ]), 1)
            self.assertFalse((output / "success.json").exists())

    def test_model_discovery_main_persists_sanitized_failure_without_success(self):
        for exit_code, status in ((1, "failed"), (2, "BLOCKED")):
            with self.subTest(exit_code=exit_code), tempfile.TemporaryDirectory(
                    prefix="native-model-main-failure-") as directory:
                output = Path(directory) / "evidence"
                output.mkdir()
                calls = []

                class Run:
                    model_discovery_exit_code = exit_code
                    model_discovery_summary = {
                        "status": "blocked" if exit_code == 2 else "failed",
                        "reason_code": "authentication_unavailable" if exit_code == 2 else "provider_error",
                        "complete": False, "model_count": 0, "effort_count": None,
                        "raw_error": "must not be copied",
                    }

                    def run(self):
                        return exit_code

                    def finalize(self, success, *, blocked=False):
                        calls.append(("finalize", success, blocked))
                        return True

                    def publish_success(self):
                        raise AssertionError("model discovery failure published success")

                with patch.object(entry, "choose_output", return_value=output), \
                        patch.object(entry, "NativeAcceptance", return_value=Run()):
                    code = entry.main([
                        "--provider", "codex:exec", "--permission", "read-only",
                        "--discover-models", "--output", str(output),
                    ])

                self.assertEqual(code, exit_code)
                self.assertEqual(calls, [("finalize", False, exit_code == 2)])
                self.assertFalse((output / "success.json").exists())
                receipt = read_json(output / "failure.json")
                self.assertEqual(receipt["status"], status)
                self.assertEqual(receipt["discovery_exit_code"], exit_code)
                self.assertEqual(receipt["model_discovery"]["reason_code"],
                                 Run.model_discovery_summary["reason_code"])
                self.assertNotIn("raw_error", receipt["model_discovery"])

    def test_main_exception_disposition_keeps_blocked_neutral_and_failures_failed(self):
        cases = (
            (BlockedFailure("authentication unavailable"), 2, True, "BLOCKED"),
            (AcceptanceFailure("provider rejected the task"), 1, False, "failed"),
            (RuntimeError("unexpected harness failure"), 1, False, "failed"),
        )
        for error, expected_code, expected_blocked, expected_status in cases:
            with self.subTest(error=type(error).__name__), tempfile.TemporaryDirectory(
                    prefix="native-main-disposition-") as directory:
                output = Path(directory) / "evidence"
                output.mkdir()
                calls = []

                class Run:
                    def run(self):
                        raise error

                    def finalize(self, success, *, blocked=False):
                        calls.append(("finalize", success, blocked))
                        return True

                    def publish_success(self):
                        raise AssertionError("failure published success")

                with patch.object(entry, "choose_output", return_value=output), \
                        patch.object(entry, "NativeAcceptance", return_value=Run()):
                    code = entry.main([
                        "--provider", "pi:json", "--permission", "read-only",
                        "--output", str(output),
                    ])

                self.assertEqual(code, expected_code)
                self.assertEqual(calls, [("finalize", False, expected_blocked)])
                self.assertEqual(read_json(output / "failure.json")["status"],
                                 expected_status)
