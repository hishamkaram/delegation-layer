"""A refusal needs a positive execution control."""

from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from scripts.acceptance.private_cli.errors import AcceptanceBlocked
from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import BoundedCommandResult
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.acceptance.private_cli.noexec import probe as noexec_state


class NoexecProbeTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="delegate-noexec-probe-")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name).resolve()
        self.noexec = self.root / "noexec"
        self.execution = self.root / "execution"
        self.noexec.mkdir()
        self.execution.mkdir()

    def run_probe(self, *outcomes):
        with patch.object(noexec_state, "run_bounded_command", side_effect=list(outcomes)) as run:
            try:
                return noexec_state.require_execution_refused(self.noexec, self.execution), run
            except AcceptanceBlocked as blocked:
                return blocked, run

    def test_refusal_is_proven_only_against_an_executing_control(self):
        evidence, run = self.run_probe(
            BoundedCommandResult(0, b""), BoundedCommandError(CommandFailure.START_FAILED)
        )
        self.assertEqual(evidence, {"control": "executed", "state_container": "execution-refused"})
        self.assertEqual(
            [call.args[0] for call in run.call_args_list],
            [[str(self.execution / ".execution-probe")], [str(self.noexec / ".execution-probe")]],
        )
        self.assertEqual(list(self.noexec.iterdir()) + list(self.execution.iterdir()), [])

    def test_an_executable_state_directory_is_blocked(self):
        blocked, _ = self.run_probe(BoundedCommandResult(0, b""), BoundedCommandResult(0, b""))
        self.assertEqual(blocked.code, "noexec-state-parent-executable")
        self.assertEqual(list(self.noexec.iterdir()), [])

    def test_a_control_that_cannot_run_blocks_before_judging_the_state_directory(self):
        for control in (BoundedCommandError(CommandFailure.START_FAILED), BoundedCommandResult(7, b"")):
            with self.subTest(control=control):
                blocked, run = self.run_probe(control)
                self.assertEqual(blocked.code, "execution-probe-unavailable")
                self.assertEqual(run.call_count, 1)

    def test_other_failures_in_the_state_directory_are_inconclusive_not_refusals(self):
        for outcome in (BoundedCommandError(CommandFailure.TIMEOUT), BoundedCommandResult(3, b"")):
            with self.subTest(outcome=outcome):
                blocked, _ = self.run_probe(BoundedCommandResult(0, b""), outcome)
                self.assertEqual(blocked.code, "noexec-state-probe-inconclusive")
                self.assertEqual(list(self.noexec.iterdir()), [])

    def test_an_unwritable_directory_blocks(self):
        self.noexec.rmdir()
        blocked, _ = self.run_probe(BoundedCommandResult(0, b""))
        self.assertEqual(blocked.code, "execution-probe-unavailable")

    def test_a_real_probe_executes_in_an_executable_directory_and_leaves_nothing(self):
        self.assertEqual(noexec_state._probe_execution(self.execution), "executed")
        self.assertEqual(list(self.execution.iterdir()), [])


if __name__ == "__main__":
    unittest.main()
