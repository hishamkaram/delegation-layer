"""Controlled CCR refusal and its cleanup evidence."""

import argparse
from pathlib import Path
import sys
import tempfile
import unittest
from types import SimpleNamespace
from unittest.mock import patch
import scripts.acceptance.provider_drivers.ccr.fixture as gate
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.processes.operations import Processes
from scripts.acceptance.tasks.operations import AdmissionFailure
from scripts.acceptance.tasks.operations import NativeTaskOps
from scripts.acceptance.provider_drivers.ccr.tests.observation import ROOT_ID
from scripts.acceptance.provider_drivers.ccr.tests.observation import cpu_refusal_observation


class ControlledRefusalTests(unittest.TestCase):
    def test_refusal_receipt_discloses_policy_of_real_positive_warmup(self):
        for cpu_guard in (True, False):
            with self.subTest(cpu_guard=cpu_guard), tempfile.TemporaryDirectory() as temporary:
                run = gate.RefusalCleanupAcceptance.__new__(gate.RefusalCleanupAcceptance)
                run.briefs = Path(temporary)
                run.args = argparse.Namespace(model="ok", cpu_guard=cpu_guard)
                run.root_id, run.refused_task_id = ROOT_ID, None
                ops = SimpleNamespace(dispatch_observations=[{}])
                observation = cpu_refusal_observation()

                def dispatch(name, _brief):
                    if name == "warm":
                        return "a" * 32
                    self.assertTrue(run.inject_refusal)
                    run.refused_task_id = observation["task_id"]
                    ops.dispatch_observations.append(observation)
                    raise AdmissionFailure("controlled refusal", observation["response"])

                with patch.object(run, "ops", ops, create=True), \
                        patch.object(run, "setup"), patch.object(run, "dispatch", side_effect=dispatch), \
                        patch.object(run, "published"):
                    receipt = run.exercise(None)
                self.assertEqual(receipt["admission_guards"], {
                    "cpu": "enabled" if cpu_guard else "disabled-by-caller", "memory": "enabled"})
                self.assertEqual(receipt["admission_guard_scope"], "positive-fixture-admissions")
                self.assertEqual(receipt["original_failure"]["response"], observation["response"])

    def test_finite_injection_uses_actual_capture_wait_and_keeps_unknown_refusal(self):
        base = Path(tempfile.mkdtemp(prefix="ccr-controlled-refusal-")).resolve(strict=True)
        owner = DirectoryOwner()
        owner.adopt_created("controlled refusal test", base, base.parent)
        processes = None

        def close_owned():
            try:
                if processes is not None and processes.drain(timeout=5):
                    raise RuntimeError("controlled refusal command closure unproven")
            except BaseException:
                owner.release()
                raise
            owner.rollback()

        self.addCleanup(close_owned)
        processes = Processes(base / "raw", {}, owner=owner)
        run = gate.RefusalCleanupAcceptance.__new__(gate.RefusalCleanupAcceptance)
        run.inject_refusal, run.refused_task_id, run.root_id = True, None, ROOT_ID
        run.args = argparse.Namespace(cpu_guard=False)
        task = "c" * 32
        argv = run.dispatch_argv(task, base / "brief")
        self.assertEqual(Path(argv[0]), Path(sys.executable))
        ops = NativeTaskOps(processes, Path("/delegate"), Path("/delegate-run"), Path("/pueue"),
                            base, base / "state", base)
        ops.root_id = ROOT_ID
        with self.assertRaises(AdmissionFailure) as caught:
            ops.dispatch("refused", task, argv)
        self.assertEqual(len(processes.entries), 1)
        self.assertEqual(processes.entries[0].result["exit_code"], 1)
        self.assertTrue(processes.entries[0].result["natural_wait"])
        observation = ops.dispatch_observations[0]
        self.assertTrue(observation["receipt_written"])
        self.assertTrue(gate.confirmed_host_cpu_refusal(observation, ROOT_ID))
        response = dict(caught.exception.response)
        self.assertEqual(response["task_record"], "unknown")
        self.assertEqual(response["failure"], {
            "code": "resource_pressure", "stage": "check-resources",
            "reason_code": "host_cpu_sustained", "next_action": "stop_and_report"})
        self.assertEqual(observation["response"], response)
        self.assertFalse(ops.tasks)
        self.assertEqual(run.refused_task_id, task)
        run.inject_refusal = True
        with self.assertRaisesRegex(RuntimeError, "only one dispatch"):
            run.dispatch_argv(task, base / "brief")

    def test_genuine_warm_refusal_is_not_the_expected_negative(self):
        with tempfile.TemporaryDirectory(prefix="ccr-warm-refusal-") as temporary:
            run = gate.RefusalCleanupAcceptance.__new__(gate.RefusalCleanupAcceptance)
            run.briefs, run.args = Path(temporary), argparse.Namespace(model="ok")
            run.inject_refusal, run.refused_task_id = False, None
            error = AdmissionFailure("warm resource refusal", cpu_refusal_observation()["response"])
            with patch.object(run, "setup"), patch.object(run, "dispatch", side_effect=error) as dispatch, \
                    patch.object(run, "published") as published:
                with self.assertRaises(AdmissionFailure) as caught:
                    run.exercise(None)
            self.assertIs(caught.exception, error)
            dispatch.assert_called_once_with("warm", run.briefs / "refusal-cleanup.txt")
            published.assert_not_called()
            self.assertFalse(run.inject_refusal)
            self.assertIsNone(run.refused_task_id)
            self.assertIsNone(run.success_receipt)

    def test_unknown_task_control_prevents_a_passed_cleanup_receipt(self):
        run = gate.RefusalCleanupAcceptance.__new__(gate.RefusalCleanupAcceptance)
        task = "c" * 32
        run.refused_task_id, run.observed_absence = task, frozenset((task,))
        run.success_receipt, run.closed, run.delegate = {}, True, Path("/delegate")
        with patch.object(gate.FixtureAcceptance, "safe_shutdown", return_value=True), \
                patch.object(run, "processes", create=True,
                             entries=[SimpleNamespace(argv=["/delegate", "status", task])]), \
                patch.object(gate.acceptance_lifecycle, "record_lifetime_closure") as closure:
            with self.assertRaisesRegex(RuntimeError, "refused task reached another Delegate"):
                run.safe_shutdown()
        closure.assert_not_called()
        self.assertEqual(run.success_receipt, {})


if __name__ == "__main__":
    unittest.main()
