"""CCR gate publication after real cleanup, including refusal and cancellation."""

import argparse
import hashlib
import json
from pathlib import Path
import sys
import tempfile
import unittest
from types import SimpleNamespace
from unittest.mock import patch
import scripts.acceptance.provider_drivers.ccr.fixture as gate
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.testing.resources import track_directory_pins
from scripts.acceptance.native import lifecycle as lifecycle_impl
from scripts.acceptance.processes.operations import Processes
from scripts.acceptance.hermetic.contract import status_document
from scripts.acceptance.hermetic.contract import status_job
from scripts.acceptance.provider_drivers.ccr.tests.observation import ROOT_ID
from scripts.acceptance.provider_drivers.ccr.tests.observation import cpu_refusal_observation


class RecordingFixture(gate.Fixture):
    """The real local HTTP fixture, recorded so the CLI stand-in can mark its events."""

    instances: list["RecordingFixture"] = []

    def __init__(self):
        super().__init__()
        RecordingFixture.instances.append(self)


def user_cancellation(task_id):
    """Delegate's closed user-cancellation collect envelope: terminal interruption, exit 1."""
    return 1, {
        "schema_version": 1, "command": "collect", "root_id": ROOT_ID, "task_id": task_id,
        "status": "interrupted", "admission": "unknown", "liveness": "undetermined",
        "publication": "unknown",
        "continuation": {"resumable": False, "mode": "native", "predecessor_task_id": task_id,
                         "session_source": "observed", "reason": "task was cancelled by the user"},
        "failure": {"code": "task_interrupted", "stage": "collect", "next_action": "stop_and_report"},
        "error": "task was interrupted before it published an outcome",
    }


def budget_timeout(task_id):
    """A budget-only stop: timed out with publication still pending, exit 3."""
    return 3, {"schema_version": 1, "command": "collect", "root_id": ROOT_ID, "task_id": task_id,
               "status": "timed_out", "pending": {"kind": "publication"}}


class FixturePublicationTests(unittest.TestCase):
    """The real exercise, cleanup, fixture finalizer and shared publisher; only CLIs are stubbed."""

    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="ccr-fixture-publication-unit-")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name).resolve(strict=True)
        self.output = self.root / "evidence"
        self.output.mkdir()
        RecordingFixture.instances = []
        self.collect_responses = {"cancel-collect": user_cancellation, "budget-collect": budget_timeout}

    def closed_run(self) -> gate.FixtureAcceptance:
        owner = DirectoryOwner()
        base = owner.create("acceptance base", self.root / "private", self.root)
        state = owner.create("acceptance state", base.directory / "state", base.directory)
        workspace = owner.create("acceptance workspace", base.directory / "workspace", base.directory)
        briefs = owner.create("acceptance briefs", base.directory / "briefs", base.directory)
        raw = owner.create("raw process captures", self.output / "processes", self.output)
        (raw.directory / "001-provider").mkdir()
        (raw.directory / "001-provider" / "stdout").write_text("raw provider capture\n")
        profile_owner = DirectoryOwner()
        profile = profile_owner.create("CCR fixture profile", self.output / "profile", self.output)
        profile_owner.create("CCR fixture data", profile.directory / "data", profile.directory)
        run = gate.FixtureAcceptance.__new__(gate.FixtureAcceptance)
        run.owned_directories = owner.transfer()
        run.fixture_directories = profile_owner.transfer()
        track_directory_pins(self, run.owned_directories + run.fixture_directories)
        run.output, run.base, run.state = self.output, base.directory, state.directory
        run.workspace, run.briefs = workspace.directory, briefs.directory
        run.processes = object.__new__(Processes)
        run.processes.capture_root = raw
        run.closed, run.success_candidate = True, None
        run.args, run.mode = argparse.Namespace(model="ok", cpu_guard=True), "read-only"
        run.tasks, run.numeric_ids = {}, {}
        run.root_id = ROOT_ID
        run.provider_executable = Path("/ccr")
        self.install_cli(run)
        return run

    def install_cli(self, run: gate.FixtureAcceptance) -> None:
        """Finite stand-ins for the Delegate, CCR and supervisor CLI calls."""
        sessions: dict[str, str] = {}

        def dispatch(name, _brief, predecessor=None):
            task_id = f"{len(run.tasks) + 1:032x}"
            run.tasks[name], run.numeric_ids[task_id] = task_id, len(run.tasks) + 1
            sessions[task_id] = sessions[predecessor] if predecessor else "session-" + name
            directory = run.state / "tasks" / task_id
            directory.mkdir(parents=True)
            for record in ("outcome.json", "provider.exit"):
                (directory / record).write_text("{}\n")
            if name in RecordingFixture.instances[-1].seen:
                (directory / "stop").mkdir()
                RecordingFixture.instances[-1].seen[name].set()
                RecordingFixture.instances[-1].disconnected[name].set()
            else:
                (directory / "result.txt").write_text("CCR_FIXTURE_OK\n")
            if name == "written":
                for target, text in (("fixture-new.txt", "edited"), ("fixture-existing.txt", "changed"),
                                     ("fixture-shell.txt", "edited")):
                    (run.workspace / target).write_text(text)
            return task_id

        def command(name, *args, expected=0):
            task_id = args[1] if args[:1] == ("collect",) else None
            if name in self.collect_responses:
                exit_code, response = self.collect_responses[name](task_id)
            else:
                exit_code = 4 if name == "missing-collect" else 0
                response = {"command": args[0], "root_id": ROOT_ID, "task_id": task_id,
                            "publication": "rejected" if exit_code == 4 else "committed"}
            # The real process runner refuses any exit outside the caller's expected contract.
            if exit_code != expected:
                raise RuntimeError(f"unexpected exit {exit_code} for {name}")
            return SimpleNamespace(json=lambda: response, result={"exit_code": exit_code})

        def client(name, _args):
            capture = run.output / "processes" / name
            capture.mkdir()
            rows = [status_job(number, "fixture:" + str(number), "ended")
                    for number in run.numeric_ids.values()]
            (capture / "stdout").write_text(json.dumps(status_document(rows)))
            return SimpleNamespace(directory=capture, result={"exit_code": 0, "natural_wait": True})

        patched_cli = patch.multiple(
            run, create=True, direct=lambda *_args, **_kwargs: None, setup=lambda: None,
            ops=SimpleNamespace(client=client, dispatch_observations=[]), dispatch=dispatch, command=command,
            wait_done=lambda *_args: None, session_ref=lambda task_id: sessions[task_id])
        patched_cli.start()
        self.addCleanup(patched_cli.stop)

    def main(self, run: gate.FixtureAcceptance, *patches, refusal_cleanup=False, cpu_guard=True):
        argv = ["acceptance/provider_drivers/ccr/fixture.py", "--output", str(self.output),
                "--cpu-guard", "true" if cpu_guard else "false"]
        if refusal_cleanup:
            argv.append("--refusal-cleanup")
        with patch.object(gate, "choose_output", return_value=self.output), \
                patch.object(gate, "prepare_fixture_acceptance", return_value=run), \
                patch.object(gate, "Fixture", RecordingFixture), \
                patch.object(sys, "argv", argv):
            for active in patches:
                active.start()
            try:
                return gate.main()
            finally:
                for active in reversed(patches):
                    active.stop()

    def test_failed_shutdown_is_not_repeated_by_real_finalizer(self):
        run = self.closed_run()
        run.closed = False
        (self.output / "success.json").write_text('{"status":"passed"}\n')

        with patch.object(run, "safe_shutdown", return_value=False) as shutdown, \
                patch.object(run, "_write_failure_diagnostics", return_value=True):
            with self.assertRaisesRegex(RuntimeError, "private supervisor cleanup was not proven"):
                gate.cleanup_fixture(run, True)

        shutdown.assert_called_once_with()
        self.assertFalse(run.closed)
        self.assertTrue(run.base.is_dir())
        self.assertTrue((self.output / "profile").is_dir())
        self.assertTrue((self.output / "processes" / "001-provider" / "stdout").is_file())
        self.assertFalse((self.output / "success.json").exists())
        self.assertIsNone(run.success_candidate)
        cleanup = json.loads((self.output / "cleanup.json").read_text())
        self.assertEqual(cleanup["status"], "retained")
        self.assertFalse(cleanup["supervisor_shutdown_observed"])

    def test_shutdown_exception_is_not_repeated_by_real_finalizer(self):
        run = self.closed_run()
        run.closed = False

        with patch.object(run, "safe_shutdown", side_effect=OSError("shutdown observation failed")) as shutdown, \
                patch.object(run, "_write_failure_diagnostics", return_value=True):
            with self.assertRaisesRegex(RuntimeError, "shutdown observation failed") as raised:
                gate.cleanup_fixture(run, False)

        shutdown.assert_called_once_with()
        self.assertIsInstance(raised.exception.__cause__, OSError)
        self.assertTrue(run.base.is_dir())
        self.assertTrue((self.output / "profile").is_dir())
        self.assertFalse((self.output / "success.json").exists())
        self.assertFalse(run.closed)

    def test_standalone_real_finalizer_still_attempts_shutdown(self):
        run = self.closed_run()
        run.closed = False

        with patch.object(run, "safe_shutdown", return_value=False) as shutdown, \
                patch.object(run, "_write_failure_diagnostics", return_value=True):
            self.assertFalse(run.finalize(False))

        shutdown.assert_called_once_with()
        self.assertTrue(run.base.is_dir())
        self.assertTrue((self.output / "profile").is_dir())
        self.assertFalse(run.closed)

    def test_refusal_mode_publishes_its_own_gate_after_real_finalization(self):
        run = self.closed_run()
        response = cpu_refusal_observation()["response"]
        expected: dict[str, object] = {"gate": "acceptance-ccr-refusal-cleanup", "status": "passed",
                                      "original_failure": {"status": "failed", "response": response}}
        run.success_receipt = expected
        with patch.object(run, "exercise", return_value=expected):
            self.assertEqual(self.main(run, refusal_cleanup=True), 0)
        self.assertEqual(json.loads((self.output / "success.json").read_text()), expected)
        self.assertFalse(run.base.exists())
        self.assertFalse((self.output / "profile").exists())

    def test_success_publishes_the_confirmed_candidate_only_after_all_cleanup(self):
        run = self.closed_run()
        profile = self.output / "profile"
        observed = []
        real_rollback = gate.rollback_owned_directories

        def rollback_after_native_cleanup(directories):
            observed.append(((self.output / lifecycle_impl.SUCCESS_CANDIDATE_NAME).is_file(),
                             (self.output / "success.json").exists(), run.base.exists()))
            return real_rollback(directories)

        self.assertEqual(self.main(run, patch.object(gate, "rollback_owned_directories",
                                                     side_effect=rollback_after_native_cleanup)), 0)
        self.assertEqual(observed, [(True, False, False)])
        data = (self.output / lifecycle_impl.SUCCESS_CANDIDATE_NAME).read_bytes()
        self.assertEqual((self.output / "success.json").read_bytes(), data)
        candidate = run.success_candidate
        self.assertIsNotNone(candidate)
        if candidate is None:
            self.fail("successful run did not commit its candidate")
        self.assertTrue(candidate.confirmed)
        self.assertEqual(candidate.sha256, hashlib.sha256(data).hexdigest())
        receipt = json.loads(data)
        self.assertEqual((receipt["gate"], receipt["status"]), (gate.FIXTURE_GATE, "passed"))
        self.assertEqual(receipt["tasks"], run.tasks)
        self.assertEqual(len(run.tasks), 8)
        self.assertFalse(profile.exists())
        self.assertFalse((self.output / "processes").exists())
        cleanup = json.loads((self.output / "cleanup.json").read_text())
        self.assertEqual((cleanup["status"], cleanup["completion"]), ("removed", "passed"))

    def test_receipts_disclose_effective_positive_admission_guards(self):
        for cpu_guard in (True, False):
            for failure in (False, True):
                with self.subTest(cpu_guard=cpu_guard, failure=failure):
                    self.setUp()
                    run = self.closed_run()
                    run.args.cpu_guard = cpu_guard
                    if failure:
                        with patch.object(run, "exercise", side_effect=RuntimeError("controlled failure")):
                            with self.assertRaisesRegex(RuntimeError, "controlled failure"):
                                self.main(run, cpu_guard=cpu_guard)
                    else:
                        self.assertEqual(self.main(run, cpu_guard=cpu_guard), 0)
                    receipt = json.loads((self.output / ("failure.json" if failure else "success.json")).read_text())
                    self.assertEqual(receipt["admission_guards"], {
                        "cpu": "enabled" if cpu_guard else "disabled-by-caller", "memory": "enabled"})
                    self.assertEqual(receipt["admission_guard_scope"], "positive-fixture-admissions")

    def test_bounded_guard_policy_survives_setup_and_runtime_failure(self):
        for cpu_guard in (True, False):
            for stage in ("prepare", "exercise"):
                with self.subTest(cpu_guard=cpu_guard, stage=stage):
                    self.setUp()
                    run = self.closed_run()
                    run.args.cpu_guard = cpu_guard
                    expected = {"admission_guard_scope": "positive-fixture-admissions",
                                "admission_guards": {"cpu": "enabled" if cpu_guard else "disabled-by-caller",
                                                     "memory": "enabled"}}
                    original = RuntimeError("not-for-upload:" + "x" * 20_000)

                    def fail(*_args, **_kwargs):
                        # Retention must not depend on a later failure receipt or projection.
                        policy = self.output / "admission-policy.json"
                        self.assertTrue(policy.is_file(), "guard policy was not recorded before setup/admission")
                        self.assertEqual(json.loads(policy.read_text()), expected)
                        raise original

                    fault = (patch.object(gate, "prepare_fixture_acceptance", side_effect=fail) if stage == "prepare"
                             else patch.object(run, "exercise", side_effect=fail))
                    with self.assertRaises(RuntimeError) as raised:
                        self.main(run, fault, cpu_guard=cpu_guard)
                    self.assertIs(raised.exception, original)
                    policy = self.output / "admission-policy.json"
                    self.assertEqual(json.loads(policy.read_text()), expected)
                    self.assertLessEqual(policy.stat().st_size, 256)

    def test_failed_cleanup_never_publishes_and_keeps_the_committed_candidate(self):
        for label, fault in (
                ("fixture-profile", patch.object(gate, "rollback_owned_directories",
                                                 side_effect=OSError("profile cleanup failed"))),
                ("native-artifacts", patch.object(lifecycle_impl, "finalize_acceptance_artifacts",
                                                  return_value=False))):
            with self.subTest(fault=label):
                self.setUp()
                run = self.closed_run()
                with self.assertRaisesRegex(RuntimeError, "fixture cleanup failed"):
                    self.main(run, fault)
                self.assertFalse((self.output / "success.json").exists())
                candidate = json.loads((self.output / lifecycle_impl.SUCCESS_CANDIDATE_NAME).read_text())
                self.assertEqual(candidate, run.success_receipt)
                failure = json.loads((self.output / "failure.json").read_text())
                self.assertTrue(failure["behavior_completed"])
                self.assertTrue(failure["passed_receipt_absent"])
                self.assertTrue((self.output / "profile").is_dir())

    def test_user_cancellation_collect_is_a_terminal_interruption(self):
        run = self.closed_run()
        observed = []

        def recorded(task_id):
            observed.append(task_id)
            return user_cancellation(task_id)

        self.collect_responses["cancel-collect"] = recorded
        self.assertEqual(self.main(run), 0)
        self.assertEqual(observed, [run.tasks["cancel"]])
        self.assertTrue((self.output / "success.json").is_file())

    def test_cancel_collect_rejects_any_other_envelope(self):
        def changed(exit_code=1, **fields):
            def response(task_id):
                _, envelope = user_cancellation(task_id)
                for key, value in fields.items():
                    if value is None:
                        envelope.pop(key)
                    else:
                        envelope[key] = value
                return exit_code, envelope
            return response

        def changed_continuation(**fields):
            # Mutate only the named fields of this task's own valid continuation.
            def response(task_id):
                exit_code, envelope = user_cancellation(task_id)
                envelope["continuation"] = {**envelope["continuation"], **fields}
                return exit_code, envelope
            return response

        cases = {
            "unrelated-exit-1": ("cancel-collect", lambda task_id: (1, {
                "command": "collect", "root_id": ROOT_ID, "task_id": task_id,
                "error": "collect failed"}), "unpublished interruption"),
            "cancelled-pending-exit-3": ("cancel-collect", changed(
                3, status="timed_out", publication=None, pending={"kind": "publication"},
                failure={"code": "task_cancelled", "stage": "collect",
                         "next_action": "stop_and_report"}), "unexpected exit 3"),
            "task-cancelled-failure": ("cancel-collect", changed(failure={
                "code": "task_cancelled", "stage": "collect", "next_action": "stop_and_report"}),
                "task_interrupted/stop_and_report"),
            "continue-next-action": ("cancel-collect", changed(failure={
                "code": "task_interrupted", "stage": "collect", "next_action": "continue_task"}),
                "task_interrupted/stop_and_report"),
            "resumable": ("cancel-collect", changed_continuation(resumable=True),
                          "automatic continuation"),
            "other-reason": ("cancel-collect", changed_continuation(reason="task was interrupted"),
                             "automatic continuation"),
            "outcome-present": ("cancel-collect", changed(outcome={"status": "ok"}),
                                "unpublished interruption"),
            "other-task": ("cancel-collect", changed(task_id="0" * 32), "changed task identity"),
            "budget-exit-1": ("budget-collect", user_cancellation, "unexpected exit 1"),
        }
        for label, (name, response, message) in cases.items():
            with self.subTest(case=label):
                self.setUp()
                self.collect_responses[name] = response
                run = self.closed_run()
                with self.assertRaisesRegex(RuntimeError, message):
                    self.main(run)
                self.assertFalse((self.output / "success.json").exists())
                failure = json.loads((self.output / "failure.json").read_text())
                self.assertFalse(failure["behavior_completed"])
                self.assertIn(message, failure["error"])

    def test_success_finalization_without_a_receipt_is_refused_not_an_attribute_error(self):
        run = self.closed_run()
        self.assertFalse(run.finalize(True))
        self.assertFalse((self.output / lifecycle_impl.SUCCESS_CANDIDATE_NAME).exists())
        self.assertFalse((self.output / "success.json").exists())
        self.assertTrue(run.base.is_dir())
        self.assertTrue((self.output / "profile").is_dir())
        with self.assertRaisesRegex(lifecycle_impl.AcceptanceFailure, "candidate was not committed"):
            run.publish_success(expected_gate=gate.FIXTURE_GATE)


if __name__ == "__main__":
    unittest.main()
