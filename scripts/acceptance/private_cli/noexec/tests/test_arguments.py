"""The external noexec scenario requires explicit state placement and a single task."""

from contextlib import redirect_stderr
import io
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

from scripts.acceptance.private_cli import application as application
from scripts.acceptance.private_cli import arguments as arguments
from scripts.acceptance.private_cli.configuration import DEFAULT_STOP_SCENARIO
from scripts.acceptance.private_cli.configuration import EXTERNAL_INSPECTION_HANDOFF_SCENARIO
from scripts.acceptance.private_cli.configuration import EXTERNAL_NOEXEC_STATE_SCENARIO
from scripts.acceptance.private_cli.configuration import SUPERVISOR_UPGRADE_RECOVERY_SCENARIO


def invocation(*extra, scenario=EXTERNAL_NOEXEC_STATE_SCENARIO):
    return [
        "acceptance-private-cli", "--source-root", "/source",
        "--pueue", "/b/pueue", "--pueued", "/b/pueued", "--output", "/b/receipt.json",
        "--scenario", scenario, *extra,
    ]


def parse(*extra, scenario=EXTERNAL_NOEXEC_STATE_SCENARIO):
    with patch.object(sys, "argv", invocation(*extra, scenario=scenario)):
        return arguments.parse_arguments()


class NoexecArgumentsTests(unittest.TestCase):
    def rejected(self, *extra, scenario=EXTERNAL_NOEXEC_STATE_SCENARIO):
        errors = io.StringIO()
        with redirect_stderr(errors), self.assertRaises(SystemExit) as raised:
            parse(*extra, scenario=scenario)
        self.assertEqual(raised.exception.code, 2)
        return errors.getvalue()

    def test_scenario_accepts_one_task_and_a_noexec_state_parent(self):
        args, workers, _ = parse("--parallel-tasks", "1", "--noexec-state-parent", "/mnt/noexec")
        self.assertEqual(args.noexec_state_parent, Path("/mnt/noexec"))
        self.assertEqual((args.scenario, workers), (EXTERNAL_NOEXEC_STATE_SCENARIO, 1))

    def test_scenario_requires_the_noexec_state_parent(self):
        self.assertIn("--noexec-state-parent is required by", self.rejected("--parallel-tasks", "1"))

    def test_other_scenarios_never_accept_a_noexec_state_parent(self):
        for scenario in ("capacity", DEFAULT_STOP_SCENARIO, EXTERNAL_INSPECTION_HANDOFF_SCENARIO,
                         SUPERVISOR_UPGRADE_RECOVERY_SCENARIO):
            with self.subTest(scenario=scenario):
                message = self.rejected("--noexec-state-parent", "/mnt/noexec", scenario=scenario)
                self.assertIn("only valid for, --scenario " + EXTERNAL_NOEXEC_STATE_SCENARIO, message)

    def test_scenario_runs_exactly_one_external_task(self):
        for count in ("0", "2", "200"):
            with self.subTest(count=count):
                self.assertIn(
                    "--parallel-tasks must be exactly 1",
                    self.rejected("--parallel-tasks", count, "--noexec-state-parent", "/mnt/noexec"),
                )

    def test_scenario_rejects_runtime_only_and_upgraded_installations(self):
        for extra in (["--runtime-only"], ["--upgraded-source-root", "/candidate"]):
            with self.subTest(extra=extra):
                message = self.rejected("--parallel-tasks", "1", "--noexec-state-parent", "/mnt/noexec", *extra)
                self.assertIn("current installation only", message)

    def test_rejection_happens_before_any_fixture_setup(self):
        with patch.object(sys, "argv", invocation("--parallel-tasks", "1")), \
                patch.object(application, "prepare_fixture") as setup, \
                redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
            application.main()
        setup.assert_not_called()


if __name__ == "__main__":
    unittest.main()
