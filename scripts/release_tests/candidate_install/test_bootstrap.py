"""Installed bootstrap success and admission through an isolated probe."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

repository_root = str(Path(__file__).resolve().parents[3])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.release_tests.candidate_install import accepted as fx
from scripts.acceptance.private_cli import capture as capture
from scripts.acceptance.private_cli.packaged_defaults import InstalledBootstrap
from scripts.release_verification.candidate_install import bootstrap as bootstrap
from scripts.release_verification.candidate_install.probe import BOOTSTRAP_SHUTDOWN
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_tests.candidate_install.probe import ROOT_ID, TASK_ID, ProbeCase


class SuccessTests(ProbeCase):
    def test_a_closed_turn_maps_to_the_observation_and_removes_the_root(self):
        result = InstalledBootstrap(
            root_id=ROOT_ID, task_id=TASK_ID, delegate=self.target.binaries.delegate, runner=self.target.binaries.delegate_run,
            client=self.target.binaries.pueue, daemon=self.target.binaries.pueued, outcome="committed", worker_result="success",
            termination_cause="completed", scope_empty=True)
        def closed(installed, _ledger):
            self.make_state(installed)
            return result

        with self.core(closed):
            observation = self.probe(self.target)
        self.assertEqual(observation, fx.bootstrap(self.target.binaries))
        self.assertEqual(observation.shutdown, BOOTSTRAP_SHUTDOWN)
        (installed, capture), = self.installs
        root = self.locations["bootstrap_root"]
        self.assertFalse(root.exists())
        self.assertEqual(root.parent, self.parent)
        self.assertEqual(installed.delegate, self.installed / "delegate")
        self.assertEqual(installed.env["PATH"].split(":")[0], str(self.installed))
        self.assertEqual(installed.env["HOME"], str(root / "h"))
        self.assertEqual(dict(installed.executables), self.target.binaries.as_mapping())
        self.assertEqual(capture.directory, root / "c")
        self.assertEqual((self.facts()["status"], self.facts()["task_id"]), ("verified", TASK_ID))


class AdmissionGuardTests(ProbeCase):
    def test_explicit_cpu_policy_reaches_the_one_real_dispatch_and_is_recorded_before_it(self):
        for cpu_guard, expected_flag, cpu_fact in (
                (None, [], "enabled"), (False, ["--cpu-guard=false"], "disabled-by-caller")):
            with self.subTest(cpu_guard=cpu_guard):
                self.commands.clear()
                self.spawns.clear()
                if cpu_guard is not None:
                    self.probe = bootstrap.InstalledBootstrapProbe(
                        receipt=self.receipt, locations=self.locations, parent=self.parent, cpu_guard=cpu_guard)
                expected = {"cpu": cpu_fact, "memory": "enabled"}
                self.on_spawn = lambda _env: self.assertEqual(self.facts()["admission_guards"], expected)
                error = self.call(VerificationError)
                self.assertEqual(error.code, "candidate_bootstrap_unresolved")
                (command,) = self.commands
                self.assertEqual(command[:2], [str(self.target.delegate), "dispatch"])
                self.assertEqual([argument for argument in command if argument.startswith("--cpu-guard")], expected_flag)
                self.assertFalse(any(argument.startswith("--memory-guard") for argument in command))
                self.assertEqual(self.facts()["admission_guards"], expected)
                self.assertEqual(self.facts()["root_disposition"], "retained")
                self.assertEqual(len(self.facts()["unresolved_ownership"]), 1)
                self.assertTrue(self.locations["bootstrap_root"].is_dir())


if __name__ == "__main__":
    unittest.main()
