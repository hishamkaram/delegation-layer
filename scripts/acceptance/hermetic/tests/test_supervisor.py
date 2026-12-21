"""Supervisor gate failures must remain failures and expose their evidence."""
from contextlib import redirect_stderr, redirect_stdout
import io
import json
from pathlib import Path
import signal
import subprocess
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch


repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from internal.lifetime.testsupport.interruption import capture_invocation
from scripts.acceptance.directories import finalization as directories_finalization
from scripts.acceptance.directories import operations as directories_operations
from scripts.acceptance.evidence import files as evidence_files
from scripts.acceptance.processes import observation as processes_observation


from scripts.acceptance.hermetic.case import Case
from scripts.acceptance.hermetic.suite import HermeticSuite
from scripts.acceptance.hermetic import case as hermetic_case
from scripts.acceptance.hermetic import suite as hermetic_suite
from scripts.acceptance.hermetic import observations as hermetic_observations
from scripts.acceptance.hermetic.scenarios import admission as scenarios_admission
from scripts.acceptance.hermetic.contract import HarnessFailure
from scripts.acceptance.hermetic.tests.fixtures import retry_case
from scripts.acceptance.testing.resources import track_directory_pins
from scripts.acceptance.processes import operations as process_operations



class OwnedDirectoryReadTests(unittest.TestCase):
    def test_live_read_rejects_replaced_parent(self):
        with tempfile.TemporaryDirectory() as temporary:
            parent = Path(temporary) / "parent"
            parent.mkdir()
            owner = directories_operations.DirectoryOwner()
            try:
                token = owner.create("capture root", parent / "capture", parent)
                token.assert_live()
                original = Path(temporary) / "original-parent"
                parent.rename(original)
                try:
                    parent.mkdir()
                    with self.assertRaisesRegex(RuntimeError, "parent was replaced"):
                        token.assert_live()
                finally:
                    if parent.exists():
                        parent.rename(Path(temporary) / "replacement-parent")
                    original.rename(parent)
            finally:
                owner.release()

    def test_live_read_rejects_replaced_directory(self):
        with tempfile.TemporaryDirectory() as temporary:
            parent = Path(temporary)
            owner = directories_operations.DirectoryOwner()
            try:
                token = owner.create("capture root", parent / "capture", parent)
                token.assert_live()
                original = parent / "original-capture"
                token.directory.rename(original)
                try:
                    token.directory.mkdir()
                    with self.assertRaisesRegex(RuntimeError, "directory was replaced"):
                        token.assert_live()
                finally:
                    if token.directory.exists():
                        token.directory.rename(parent / "replacement-capture")
                    original.rename(token.directory)
            finally:
                owner.release()


class WaitUntilTests(unittest.TestCase):
    def test_default_timeout_preserves_failure_contract(self):
        with self.assertRaisesRegex(RuntimeError, "observation expired: fixture"):
            processes_observation.wait_until(lambda: False, timeout=0, description="fixture")

    def test_custom_timeout_raises_the_supplied_exception(self):
        expired = subprocess.TimeoutExpired(["fixture"], 0)
        with self.assertRaises(subprocess.TimeoutExpired) as raised:
            processes_observation.wait_until(lambda: False, timeout=0, timeout_error=expired)
        self.assertIs(raised.exception, expired)

    def test_custom_timeout_preserves_predicate_failure(self):
        failure = OSError("injected observation failure")

        def predicate():
            raise failure

        with self.assertRaises(OSError) as raised:
            processes_observation.wait_until(
                predicate, timeout=0,
                timeout_error=subprocess.TimeoutExpired(["fixture"], 0),
            )
        self.assertIs(raised.exception, failure)

    def test_custom_timeout_preserves_retry_and_success_value(self):
        result = {"ready": True}
        values = iter((False, result))
        with patch("scripts.acceptance.processes.observation.time.monotonic",
                   return_value=0), \
                patch("scripts.acceptance.processes.observation.time.sleep"):
            observed = processes_observation.wait_until(
                lambda: next(values), timeout=1,
                timeout_error=subprocess.TimeoutExpired(["fixture"], 1),
            )
        self.assertIs(observed, result)


class SupervisorDiagnosticsTests(unittest.TestCase):
    def test_hermetic_case_constructor_rolls_back_allocated_base(self):
        with tempfile.TemporaryDirectory() as temporary:
            base = Path(temporary) / "case"

            def allocate(**_kwargs):
                base.mkdir()
                return str(base)

            with patch.object(hermetic_case.tempfile, "mkdtemp",
                       side_effect=allocate), \
                    patch.object(Case, "_create_layout",
                                 side_effect=OSError("injected layout failure")):
                with self.assertRaisesRegex(OSError, "layout failure"):
                    Case(suite=SimpleNamespace(), case_id="constructor")
            self.assertFalse(base.exists())

    def test_hermetic_case_constructor_rolls_back_when_base_resolve_fails(self):
        with tempfile.TemporaryDirectory() as temporary:
            base = Path(temporary) / "case"
            canonical_base = base.parent.resolve(strict=True) / base.name

            def allocate(**_kwargs):
                base.mkdir()
                return str(base)

            original_resolve = hermetic_case.Path.resolve

            def fail_base_resolve(path, *args, **kwargs):
                if path == canonical_base:
                    raise OSError("injected base resolve failure")
                return original_resolve(path, *args, **kwargs)

            with patch.object(hermetic_case.tempfile, "mkdtemp", side_effect=allocate), \
                    patch.object(hermetic_case.Path, "resolve", new=fail_base_resolve):
                with self.assertRaisesRegex(OSError, "base resolve failure"):
                    Case(suite=SimpleNamespace(), case_id="resolve")
            self.assertFalse(base.exists())

    def test_failed_process_construction_rolls_back_its_owned_capture(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            processes = process_operations.Processes(root / "processes", {"PATH": "/usr/bin"})
            track_directory_pins(self, (processes.capture_root,))
            with patch.object(process_operations, "write_json",
                              side_effect=OSError("injected setup failure")), \
                    patch.object(process_operations.subprocess, "Popen") as popen:
                with self.assertRaisesRegex(OSError, "setup failure"):
                    processes.start("failed", ["/bin/sh"], root)
            popen.assert_not_called()
            self.assertEqual(processes.entries, [])
            self.assertEqual(list(processes.directory.iterdir()), [])

    def test_uncertain_popen_failure_fails_case_finish_and_retains_descriptor(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            processes = process_operations.Processes(root / "processes", {"PATH": "/usr/bin"})
            track_directory_pins(self, (processes.capture_root,))
            # The fake raises from inside Popen and creates no child.
            with patch.object(process_operations.subprocess, "Popen",
                              side_effect=OSError("injected errpipe failure")):
                with self.assertRaisesRegex(OSError, "errpipe failure"):
                    processes.start("uncertain", ["/bin/sh"], root)
            capture = processes.directory / "001-uncertain"
            self.assertTrue((capture / "invocation.json").is_file())
            descriptor = {"pid": None, "argv": ["/bin/sh"], "directory": str(capture)}
            case = object.__new__(Case)
            case.base = root / "private-base"
            case.base.mkdir()
            case.case_id = "uncertain-start"
            case.suite = SimpleNamespace(output=root / "evidence")
            case.processes = processes
            destination = case.suite.output / "cases" / case.case_id
            with patch.object(hermetic_case, "rollback_owned_directories") as rollback, \
                    self.assertRaisesRegex(hermetic_case.HarnessFailure, "remained active"):
                case.finish()
            rollback.assert_not_called()
            self.assertFalse((destination / "receipt.json").exists())
            case.retain_failure(RuntimeError("injected failure"))
            failure = json.loads((destination / "failure.json").read_text())
            self.assertEqual(failure["unresolved_owned_processes"], [descriptor])
            self.assertEqual(sorted(path.name for path in capture.iterdir()),
                             ["invocation.json", "stderr", "stdout"])
            self.assertFalse(processes.finished_naturally())

    def test_process_constructor_collision_keeps_preexisting_capture(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            processes = process_operations.Processes(root / "processes", {"PATH": "/usr/bin"})
            track_directory_pins(self, (processes.capture_root,))
            collision = processes.directory / "001-collision"
            collision.mkdir()
            sentinel = collision / "preexisting.txt"
            sentinel.write_text("keep")

            with self.assertRaises(FileExistsError):
                processes.start("collision", ["/bin/sh"], root)

            self.assertEqual(processes.entries, [])
            self.assertEqual(sentinel.read_text(), "keep")

    def test_drain_retains_signaled_child_as_unresolved(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            processes = process_operations.Processes(root / "processes")
            track_directory_pins(self, (processes.capture_root,))
            command, trigger = capture_invocation()
            process = processes.start("signaled", command, root, stdin=trigger)

            pending = processes.drain(timeout=1)

            self.assertEqual(len(pending), 1)
            self.assertEqual(pending[0]["pid"], process.pid)
            self.assertFalse(process.result["natural_wait"])
            self.assertEqual(process.result["exit_code"], -signal.SIGTERM)
            self.assertFalse(processes.finished_naturally())

    def test_directory_owner_rolls_back_only_created_exact_paths(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            shared = root / "shared"
            shared.mkdir()
            parent = shared / "owned-parent"
            child = parent / "owned-child"
            owner = directories_operations.DirectoryOwner()
            owner.create("parent", parent, shared)
            owner.create("child", child, parent)

            self.assertTrue(owner.rollback())
            self.assertFalse(parent.exists())
            self.assertTrue(shared.is_dir())

    def test_directory_owner_does_not_create_a_preexisting_collision(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            parent = root / "parent"
            parent.mkdir()
            collision = parent / "run"
            collision.mkdir()
            sentinel = collision / "preexisting.txt"
            sentinel.write_text("keep")
            owner = directories_operations.DirectoryOwner()

            with self.assertRaises(FileExistsError):
                owner.create("run", collision, parent)

            self.assertTrue(owner.rollback())
            self.assertEqual(sentinel.read_text(), "keep")

    def test_directory_owner_rejects_replaced_path_during_finalization(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            output = root / "evidence"
            output.mkdir()
            parent = root / "parent"
            parent.mkdir()
            owned = parent / "run"
            owner = directories_operations.DirectoryOwner()
            owner.create("run", owned, parent)
            transferred = owner.transfer()

            owned.rename(parent / "original")
            owned.mkdir()
            (owned / "replacement.txt").write_text("keep")

            self.assertFalse(directories_finalization.finalize_acceptance_artifacts(
                output, True, transferred, True,
            ))
            self.assertTrue((owned / "replacement.txt").is_file())
            self.assertTrue((parent / "original").is_dir())

    def test_process_start_receipt_failure_retains_spawned_process(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            cwd = root / "cwd"
            cwd.mkdir()

            class FakePopen:
                def __init__(self, *_args, **_kwargs):
                    self.pid = 701
                    self.returncode = None

                def poll(self):
                    return self.returncode

                def wait(self):
                    return self.returncode

            original_write_json = evidence_files.write_json

            def fail_started(path, *args, **kwargs):
                if Path(path).name == "started.json":
                    raise OSError("injected started receipt failure")
                return original_write_json(path, *args, **kwargs)

            processes = process_operations.Processes(root / "processes", {"PATH": "/usr/bin"})
            track_directory_pins(self, (processes.capture_root,))
            lifecycle_owner = SimpleNamespace(process=None)
            with patch.object(process_operations.subprocess, "Popen", FakePopen), \
                    patch.object(process_operations, "write_json", side_effect=fail_started):
                with self.assertRaisesRegex(OSError, "started receipt"):
                    processes.start("caller", ["/bin/sh"], cwd,
                                    on_spawned=lambda process: setattr(lifecycle_owner, "process", process))

            self.assertEqual(len(processes.entries), 1)
            process = processes.entries[0]
            self.assertIs(lifecycle_owner.process, process)
            self.assertEqual(process.pid, 701)
            self.assertEqual(processes.drain(timeout=0), [{
                "pid": 701, "argv": ["/bin/sh"],
                "directory": str(root / "processes" / "001-caller"),
            }])

            process.process.returncode = 0
            self.assertEqual(process.poll()["exit_code"], 0)
            self.assertEqual(processes.drain(timeout=0), [])

    def test_process_ownership_transfer_failure_retains_spawned_process(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            processes = process_operations.Processes(root / "processes")
            track_directory_pins(self, (processes.capture_root,))
            with patch.object(directories_operations.DirectoryOwner, "transfer_child_to",
                              side_effect=OSError("injected ownership transfer failure")):
                with self.assertRaisesRegex(OSError, "ownership transfer failure"):
                    processes.start(
                        "finite-child",
                        [sys.executable, "-c", "pass"],
                        root,
                    )

            self.assertEqual(len(processes.entries), 1)
            process = processes.entries[0]
            self.assertIsNotNone(process.process)
            self.assertEqual(process.wait(timeout=10, expected=0), 0)
            self.assertEqual(processes.drain(timeout=0), [])

    def test_failed_case_snapshot_retains_logs_and_symlinks(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            case = object.__new__(Case)
            case.base = root / "private-base"
            case.base.mkdir()
            case.case_id = "failed-case"
            case.suite = SimpleNamespace(output=root / "evidence")
            case.processes = Mock(spec=process_operations.Processes,
                                  drain=Mock(return_value=[{"pid": 123, "termination": "unknown"}]))
            (case.base / "stderr").write_bytes(b"diagnostic bytes")
            (case.base / "unavailable-link").symlink_to(root / "not-present")
            case.retain_failure(RuntimeError("injected failure"))
            destination = case.suite.output / "cases" / case.case_id
            copied = destination / "private-base"
            self.assertEqual((copied / "stderr").read_bytes(), b"diagnostic bytes")
            self.assertTrue((copied / "unavailable-link").is_symlink())
            self.assertEqual((copied / "unavailable-link").readlink(), root / "not-present")
            self.assertTrue(case.base.exists())
            failure = json.loads((destination / "failure.json").read_text())
            self.assertTrue(failure["termination_unknown_preserved"])
            self.assertEqual(failure["unresolved_owned_processes"][0]["pid"], 123)

    def test_failed_case_is_reported_and_keeps_nonzero_exit(self):
        with tempfile.TemporaryDirectory() as temporary:
            suite = self.suite(temporary, "fail")
            stderr = io.StringIO()
            with redirect_stderr(stderr):
                with self.assertRaises(SystemExit) as exit_result:
                    suite.run_targeted(["C07-locked-unknown"])
            self.assertEqual(exit_result.exception.code, 1)
            self.assertIn("FAIL C07-locked-unknown: injected assertion", stderr.getvalue())
            self.assertIn("injected traceback", stderr.getvalue())
            summary = json.loads((suite.output / "summary.json").read_text())
            self.assertEqual(summary["counts"], {"pass": 0, "fail": 1})
            self.assertEqual(summary["cases"], suite.results)

    def test_passing_case_does_not_emit_failure_diagnostics(self):
        with tempfile.TemporaryDirectory() as temporary:
            suite = self.suite(temporary, "pass")
            stderr, stdout = io.StringIO(), io.StringIO()
            with redirect_stderr(stderr), redirect_stdout(stdout):
                suite.run_targeted(["C07-locked-unknown"])
            self.assertEqual(stderr.getvalue(), "")
            self.assertIn("PASS hermetic H targeted: 1 cases", stdout.getvalue())

    @staticmethod
    def suite(directory, status):
        class RecordedSuite(HermeticSuite):
            def run_case(self, case_id, fn, **kwargs):
                self.results.append({"case": case_id, "status": status,
                                     "error": "injected assertion", "traceback": "injected traceback"})

        suite = object.__new__(RecordedSuite)
        suite.source_root = Path(directory)
        suite.output = Path(directory)
        suite.results = []
        return suite


class CaseFinalizationTests(unittest.TestCase):
    def fake_case(self, root, case_id, events):
        output = root / "output"
        output.mkdir()
        source = root / "private-base"
        source.mkdir()
        (source / "diagnostic.txt").write_text("source evidence\n")
        destination = output / "cases" / case_id
        case = object.__new__(Case)
        case.case_id = case_id
        case.base = source
        case.suite = SimpleNamespace(output=output)
        case.provider_release = None
        case.external_wait_required = False
        case.external_wait_observed = None
        case.external_wait_unknown = {}
        case.owned_directories = ("owned-token",)
        case.outcome = None
        case.processes = Mock(spec=process_operations.Processes, drain=Mock(return_value=[]),
                              finished_naturally=Mock(return_value=True))

        def copy_evidence():
            events.append("copy")
            destination.mkdir(mode=0o700, parents=True, exist_ok=True)
            (destination / "diagnostic.txt").write_text("diagnostic snapshot\n")
            return destination

        def receipt():
            events.append("receipt")
            return {"case": case_id}

        self.enterContext(patch.object(case, "copy_evidence", side_effect=copy_evidence))
        self.enterContext(patch.object(case, "receipt", side_effect=receipt))
        return case, output, source, destination

    @staticmethod
    def suite(output):
        suite = object.__new__(HermeticSuite)
        suite.output = output
        suite.results = []
        return suite

    def test_unknown_external_wait_cannot_publish_or_pass(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            events = []
            case, output, source, destination = self.fake_case(root, "unknown-wait", events)
            case.external_wait_required = True
            case.external_wait_observed = False
            case.external_wait_unknown = {"helper-invocation": 701}
            case.suite = self.suite(output)
            suite = case.suite

            with patch.object(hermetic_suite, "Case", return_value=case), \
                    patch.object(hermetic_case, "rollback_owned_directories") as rollback:
                suite.run_case(case.case_id, lambda _case: None)

            self.assertEqual(suite.results[0]["status"], "fail")
            self.assertNotIn("write-receipt", events)
            self.assertFalse((destination / "receipt.json").exists())
            self.assertTrue((destination / "failure.json").exists())
            self.assertTrue(source.exists())
            rollback.assert_not_called()

    def test_receipt_is_written_only_after_rollback(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            events = []
            case, _output, _source, _destination = self.fake_case(root, "ordering", events)

            def rollback(_tokens):
                events.append("rollback")
                return True

            def write_receipt(path, _value, **_kwargs):
                self.assertEqual(path.name, "receipt.json")
                events.append("write-receipt")

            with patch.object(hermetic_case, "rollback_owned_directories", side_effect=rollback), \
                    patch.object(hermetic_case, "write_json", side_effect=write_receipt):
                result = case.finish()

            self.assertEqual(result["status"], "pass")
            self.assertEqual(events, ["copy", "receipt", "rollback", "write-receipt"])

    def test_rollback_failure_is_a_case_failure_and_retains_source_evidence(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            events = []
            case, output, source, destination = self.fake_case(root, "rollback-failure", events)
            case.suite = self.suite(output)
            suite = case.suite

            def rollback(_tokens):
                events.append("rollback")
                raise RuntimeError("injected rollback failure")

            with patch.object(hermetic_suite, "Case", return_value=case), \
                    patch.object(hermetic_case, "rollback_owned_directories", side_effect=rollback):
                suite.run_case(case.case_id, lambda _case: None)

            self.assertEqual(suite.results[0]["status"], "fail")
            self.assertIn("rollback failure", suite.results[0]["error"])
            self.assertFalse((destination / "receipt.json").exists())
            self.assertTrue((destination / "private-base" / "diagnostic.txt").exists())
            self.assertTrue(source.exists())
            self.assertEqual(events, ["copy", "receipt", "rollback"])


class ControlOwnerIdentityTests(unittest.TestCase):
    def test_control_owner_rejects_non_text_command_identity(self):
        with patch.object(hermetic_observations, "supervisor_observer_events_for_entry",
                          return_value=[{"command": {"command_id": 7}}]), \
                patch.object(hermetic_observations, "events", return_value=[]):
            with self.assertRaisesRegex(HarnessFailure, "no valid command ID"):
                hermetic_observations.control_owner_completion_for_entry(None, {})


class A06RetryObservationTests(unittest.TestCase):
    def test_a06_waits_for_exact_retry_observer_before_counts(self):
        with tempfile.TemporaryDirectory() as temporary:
            case, events = retry_case(Path(temporary))
            with patch.object(scenarios_admission, "wait_entry", side_effect=lambda _case, *args, **kwargs: case.wait_entry(*args, **kwargs)), \
                    patch.object(scenarios_admission, "observe_helper_completion_if_present", side_effect=lambda _case, *args, **kwargs: case.observe_helper_completion_if_present(*args, **kwargs)), \
                    patch.object(scenarios_admission, "wait_entry_after", side_effect=lambda _case, *args, **kwargs: case.wait_entry_after(*args, **kwargs)), \
                    patch.object(scenarios_admission, "wait_completion", side_effect=lambda _case, *args, **kwargs: case.wait_completion(*args, **kwargs)), \
                    patch.object(scenarios_admission, "wait_supervisor_completion", side_effect=lambda _case, *args, **kwargs: case.wait_supervisor_completion(*args, **kwargs)), \
                    patch.object(hermetic_observations, "invocation_counts", side_effect=lambda _case: case.counts()):
                scenarios_admission.run_a06(case)
            self.assertEqual(case.assertion, ("enqueue", {"enqueue-first"}))
            self.assertEqual(
                events[events.index("observer:enqueue-first"):],
                [
                    "observer:enqueue-first",
                    "release-enqueue",
                    "status:stashed",
                    "retry-dispatch",
                    "retry-entry",
                    "helper:enqueue-retry",
                    "observer:enqueue-retry",
                    "counts",
                ],
            )


class AcceptanceArtifactCleanupTests(unittest.TestCase):
    def test_failure_cleanup_budget_is_finite(self):
        with patch("scripts.acceptance.processes.observation.time.monotonic",
                   side_effect=(10.0, 12.0, 16.0)), \
                patch("scripts.acceptance.processes.observation.time.sleep") as sleep:
            deadline = processes_observation.failure_cleanup_deadline(5)
            self.assertTrue(processes_observation.wait_for_failure_cleanup(deadline, 10))
            self.assertFalse(processes_observation.wait_for_failure_cleanup(deadline, 1))
        sleep.assert_called_once_with(3.0)

    def test_cleanup_preserves_shared_parent_unless_ownership_is_explicit(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            output = root / "evidence"
            output.mkdir()
            shared_parent = root / "shared"
            owned = shared_parent / "run"
            owned.mkdir(parents=True)
            owner = directories_operations.DirectoryOwner()
            owner.adopt_created("state", owned, shared_parent)

            self.assertTrue(directories_finalization.finalize_acceptance_artifacts(
                output, True, owner.transfer(), True,
            ))
            self.assertTrue(shared_parent.is_dir())

            owned_parent = root / "owned-shared"
            owner = directories_operations.DirectoryOwner()
            owner.create("owned parent", owned_parent, root)
            second = owned_parent / "run-2"
            owner.create("state", second, owned_parent)
            self.assertTrue(directories_finalization.finalize_acceptance_artifacts(
                output, True, owner.transfer(), True,
            ))
            self.assertFalse(owned_parent.exists())

    def test_completed_run_removes_only_its_owned_roots_and_raw_process_captures(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            output = root / "evidence"
            output.mkdir()
            (output / "summary.json").write_text("compact receipt\n")
            owner = directories_operations.DirectoryOwner()
            captures = owner.create("raw process captures", output / "processes", output)
            (captures.directory / "001-provider").mkdir()
            (captures.directory / "001-provider" / "stdout").write_bytes(b"raw output")
            state_parent = root / "states"
            state = state_parent / "run"
            workspace_parent = root / "workspaces"
            workspace = workspace_parent / "run"
            state.mkdir(parents=True)
            workspace.mkdir(parents=True)
            owner.adopt_created("workspace", workspace, workspace_parent)
            owner.adopt_created("state", state, state_parent)
            tokens = owner.transfer()

            self.assertTrue(directories_finalization.finalize_acceptance_artifacts(
                output,
                True,
                tokens,
                True,
                raw_process_captures_token=captures,
            ))

            self.assertFalse(state.exists())
            self.assertFalse(workspace.exists())
            self.assertFalse((output / "processes").exists())
            self.assertEqual((output / "summary.json").read_text(), "compact receipt\n")
            receipt = json.loads((output / "cleanup.json").read_text())
            self.assertEqual(receipt["status"], "removed")
            self.assertEqual(receipt["removed"], ["state", "workspace", "raw process captures"])
            self.assertEqual(receipt["raw_process_captures"], "removed")

    def test_unclosed_supervisor_retains_all_test_artifacts(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            output = root / "evidence"
            output.mkdir()
            state_parent = root / "states"
            state = state_parent / "run"
            state.mkdir(parents=True)
            owner = directories_operations.DirectoryOwner()
            captures = owner.create("raw process captures", output / "processes", output)
            owner.adopt_created("state", state, state_parent)
            directories = owner.transfer()
            track_directory_pins(self, directories)

            self.assertFalse(directories_finalization.finalize_acceptance_artifacts(
                output, False, directories, True,
                raw_process_captures_token=captures,
            ))

            self.assertTrue(state.is_dir())
            self.assertTrue((output / "processes").is_dir())
            receipt = json.loads((output / "cleanup.json").read_text())
            self.assertEqual(receipt["status"], "retained")
            self.assertFalse(receipt["supervisor_shutdown_observed"])

    def test_unowned_raw_process_captures_refuse_success_cleanup(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            output = root / "evidence"
            output.mkdir()
            captures = output / "processes"
            captures.mkdir()
            sentinel = captures / "pre-existing.txt"
            sentinel.write_text("owned by another run")
            state_parent = root / "states"
            state = state_parent / "run"
            state.mkdir(parents=True)
            owner = directories_operations.DirectoryOwner()
            owner.adopt_created("state", state, state_parent)
            directories = owner.transfer()
            track_directory_pins(self, directories)

            self.assertFalse(directories_finalization.finalize_acceptance_artifacts(
                output, True, directories, True,
            ))

            self.assertTrue(state.exists())
            self.assertEqual(sentinel.read_text(), "owned by another run")
            self.assertFalse((output / "cleanup.json").exists())

    def test_failed_run_keeps_raw_process_captures_but_removes_closed_state(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            output = root / "evidence"
            output.mkdir()
            state_parent = root / "states"
            state = state_parent / "run"
            state.mkdir(parents=True)
            owner = directories_operations.DirectoryOwner()
            captures = owner.create("raw process captures", output / "processes", output)
            owner.adopt_created("state", state, state_parent)

            self.assertTrue(directories_finalization.finalize_acceptance_artifacts(
                output, True, owner.transfer(), False,
                raw_process_captures_token=captures,
            ))

            self.assertFalse(state.exists())
            self.assertTrue((output / "processes").is_dir())
            receipt = json.loads((output / "cleanup.json").read_text())
            self.assertEqual(receipt["completion"], "failed")
            self.assertEqual(receipt["raw_process_captures"], "retained")

    def test_failed_run_can_remove_raw_captures_after_bounded_diagnostics(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            output = root / "evidence"
            output.mkdir()
            state_parent = root / "states"
            state = state_parent / "run"
            state.mkdir(parents=True)
            owner = directories_operations.DirectoryOwner()
            captures = owner.create("raw process captures", output / "processes", output)
            (captures.directory / "001-provider").mkdir()
            (captures.directory / "001-provider" / "stdout").write_bytes(b"bounded receipt exists")
            owner.adopt_created("state", state, state_parent)

            self.assertTrue(directories_finalization.finalize_acceptance_artifacts(
                output, True, owner.transfer(), False,
                remove_failed_process_captures=True,
                raw_process_captures_token=captures,
            ))

            self.assertFalse(state.exists())
            self.assertFalse((output / "processes").exists())
            receipt = json.loads((output / "cleanup.json").read_text())
            self.assertEqual(receipt["completion"], "failed")
            self.assertEqual(receipt["raw_process_captures"], "removed")

    def test_cleanup_refuses_a_directory_that_contains_its_evidence(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            output = root / "state" / "evidence"
            output.mkdir(parents=True)
            owner = directories_operations.DirectoryOwner()
            owner.adopt_created("state", root / "state", root)
            directories = owner.transfer()
            track_directory_pins(self, directories)

            self.assertFalse(directories_finalization.finalize_acceptance_artifacts(
                output, True, directories, True,
            ))

            self.assertTrue(output.is_dir())

    def test_cleanup_refuses_a_symlinked_evidence_directory(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            target = root / "target"
            target.mkdir()
            output = root / "evidence"
            output.symlink_to(target, target_is_directory=True)

            self.assertFalse(directories_finalization.finalize_acceptance_artifacts(
                output, True, (), True,
            ))
            self.assertTrue(target.is_dir())


if __name__ == "__main__":
    unittest.main()
