"""Native supervisor acceptance driver cleanup and failure paths."""

from __future__ import annotations

from pathlib import Path
import subprocess
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch

import scripts.acceptance.supervisor.cli as native
from scripts.acceptance.processes.control import capture, run as operations
from scripts.acceptance.processes.control.contracts import BoundedCommandError, CommandFailure
from scripts.acceptance.testing.resources import track_directory_pins
from scripts.acceptance.tasks.operations import NativeTaskOps


class FailureCleanupTests(unittest.TestCase):
    def test_base_resolve_fault_has_an_owned_rollback(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve()
            (root / "go.mod").write_text("module fixture\n")
            (root / "pueue").touch()
            (root / "pueued").touch()
            base = root / "private"
            resolve = Path.resolve

            def allocate(**_options):
                base.mkdir()
                return str(base)

            def refuse_base(path, *args, **kwargs):
                if path == base:
                    raise OSError("base observation failed")
                return resolve(path, *args, **kwargs)

            with (
                patch.object(tempfile, "mkdtemp", side_effect=allocate),
                patch.object(Path, "resolve", new=refuse_base),
                self.assertRaisesRegex(OSError, "base observation failed"),
            ):
                native.NativeSuite(root, root / "pueue", root / "pueued", root / "out")
            self.assertFalse(base.exists())

    def test_fixture_build_rollback_requires_a_settled_wait_despite_pipe_failure(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve()
            (root / "go.mod").write_text("module fixture\n")
            (root / "internal/testutil/harnesscli/cmd/delegate").mkdir(parents=True)
            for command in ("pueue", "pueued"):
                (root / command).touch()

            for attempt, status in enumerate((None, 7)):
                base = root / f"base-{attempt}"
                output = root / f"output-{attempt}"
                child = Mock(returncode=None)
                child.stdout.fileno.return_value = 12
                child.stderr.fileno.return_value = 13
                child.stdout.close.side_effect = OSError("close failed")

                def allocate(**_kwargs):
                    base.mkdir()
                    return str(base)

                def wait(*, timeout):
                    if status is None:
                        raise subprocess.TimeoutExpired("build", timeout)
                    child.returncode = status
                    return status

                child.wait.side_effect = wait
                with (
                    self.subTest(status=status),
                    patch.object(native.tempfile, "mkdtemp", side_effect=allocate),
                    patch.object(operations.subprocess, "Popen", return_value=child) as spawn,
                    patch.object(capture.selectors, "DefaultSelector", side_effect=OSError("capture unavailable")),
                ):
                    with self.assertRaises(RuntimeError) as caught:
                        native.NativeSuite(root, root / "pueue", root / "pueued", output)
                    spawn.assert_called_once()
                    self.assertEqual(spawn.call_args.args[0][:2], ["go", "build"])
                    child.wait.assert_called()
                    child.stdout.close.assert_called_once()
                    child.stderr.close.assert_called_once()
                    self.assertEqual(base.exists(), status is None)
                    self.assertEqual((output / "processes").exists(), status is None)
                    install_error = caught.exception
                    if status is None:
                        self.assertIn("fixture installation closure unproven", str(install_error))
                        install_error = install_error.__cause__
                    else:
                        child.kill.assert_not_called()
                    if not isinstance(install_error, RuntimeError):
                        self.fail("fixture installation failure was lost")
                    failure = install_error.__cause__
                    if not isinstance(failure, BoundedCommandError):
                        self.fail("installation failure lost its bounded command diagnosis")
                    self.assertIs(failure.reason, CommandFailure.CAPTURE_UNAVAILABLE)
                    self.assertEqual(failure.exit_code, status)
                    if status is None:
                        if not isinstance(failure.__cause__, BoundedCommandError):
                            self.fail("pipe close failure lost the unverified Wait")
                        self.assertIs(failure.__cause__.reason, CommandFailure.TERMINATION_TIMEOUT)

    def test_constructor_rolls_back_allocated_private_base(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            tools = root / "tools"
            tools.mkdir()
            (tools / "go.mod").write_text("module fixture\n")
            pueue = root / "pueue"
            pueued = root / "pueued"
            pueue.write_bytes(b"pueue")
            pueued.write_bytes(b"pueued")
            output = root / "output"
            base = root / "private"

            def allocate(**_kwargs):
                base.mkdir()
                return str(base)

            with patch.object(native.tempfile, "mkdtemp", side_effect=allocate), \
                    patch.object(native, "Processes",
                                 side_effect=OSError("injected process owner failure")):
                with self.assertRaisesRegex(OSError, "process owner failure"):
                    native.NativeSuite(tools, pueue, pueued, output)
            self.assertFalse(base.exists())

    def suite(self):
        suite = native.NativeSuite.__new__(native.NativeSuite)
        suite.processes = Mock(spec=native.Processes)
        suite.delegate = Path("/tmp/delegate")
        suite.runner = Path("/tmp/delegate-run")
        suite.pueue = Path("/tmp/pueue")
        suite.base = Path("/tmp/native-base")
        suite.root = Path("/tmp/native-root")
        suite.output = Path("/tmp/native-output")
        suite.config_path = Path("/tmp/native-config")
        suite.daemon = object()
        suite.task_id = "b" * 32
        suite.dispatch_attempted = True
        suite.admitted = True
        suite.root_id = "a" * 32
        suite.task_dir = Path("/tmp/native-root") / "tasks" / suite.task_id
        return suite

    def test_shared_cleanup_cannot_shutdown_without_terminal_capture_proof(self):
        suite = self.suite()
        calls, phases = [], []
        status = {"tasks": {"1": {"label": "delegate:" + suite.root_id + ":" + suite.task_id}}}

        def canonical(_owner, _status):
            phases.append("canonical")
            return True

        def terminal():
            phases.append("terminal")
            return False

        def retain(owner):
            if not owner.failure_queue_finished(status):
                return False
            calls.append("shutdown")
            return True

        with patch.object(NativeTaskOps, "failure_queue_finished", autospec=True, side_effect=canonical), \
                patch.object(native.ProofGatedTaskOps, "retain_failure_ownership", autospec=True, side_effect=retain), \
                patch.object(suite, "supervisor_numeric_task_id", return_value=7), \
                patch.object(suite, "failure_terminal_proof", side_effect=terminal):
            self.assertFalse(suite.retained_failure_cleanup())
        self.assertEqual(calls, [])
        self.assertEqual(phases, ["canonical", "terminal"])

    def test_shared_cleanup_uses_shutdown_only_after_terminal_capture_proof(self):
        suite = self.suite()
        calls, phases = [], []
        status = {"tasks": {"1": {"label": "delegate:" + suite.root_id + ":" + suite.task_id}}}

        def canonical(_owner, _status):
            phases.append("canonical")
            return True

        def terminal():
            phases.append("terminal")
            return True

        def retain(owner):
            if not owner.failure_queue_finished(status):
                return False
            calls.append("shutdown")
            return True

        with patch.object(NativeTaskOps, "failure_queue_finished", autospec=True, side_effect=canonical), \
                patch.object(native.ProofGatedTaskOps, "retain_failure_ownership", autospec=True, side_effect=retain), \
                patch.object(suite, "supervisor_numeric_task_id", return_value=7), \
                patch.object(suite, "failure_terminal_proof", side_effect=terminal):
            self.assertTrue(suite.retained_failure_cleanup())
        self.assertEqual(calls, ["shutdown"])
        self.assertEqual(phases, ["canonical", "terminal"])

    def test_canonical_queue_refusal_does_not_consult_native_terminal_proof(self):
        suite = self.suite()

        def retain(owner):
            return owner.failure_queue_finished({"tasks": {}})

        with patch.object(NativeTaskOps, "failure_queue_finished", return_value=False), \
                patch.object(native.ProofGatedTaskOps, "retain_failure_ownership", autospec=True, side_effect=retain), \
                patch.object(suite, "supervisor_numeric_task_id", return_value=7), \
                patch.object(suite, "failure_terminal_proof") as terminal:
            self.assertFalse(suite.retained_failure_cleanup())
        terminal.assert_not_called()

    def test_unknown_ownership_never_uses_canonical_or_native_shutdown_proof(self):
        suite = self.suite()

        def retain(owner):
            return owner.failure_queue_finished({"tasks": {}})

        with patch.object(NativeTaskOps, "failure_queue_finished", return_value=True) as canonical, \
                patch.object(native.ProofGatedTaskOps, "retain_failure_ownership", autospec=True, side_effect=retain), \
                patch.object(suite, "failure_terminal_proof") as terminal:
            self.assertFalse(suite.retain_unknown_failure_ownership())
        canonical.assert_not_called()
        terminal.assert_not_called()

    def test_early_finish_failure_refreshes_exact_done_row_before_proof(self):
        suite = self.suite()
        with tempfile.TemporaryDirectory() as directory:
            suite.task_dir = Path(directory)
            (suite.task_dir / "provider.exit").write_text("{}")
            (suite.task_dir / "supervisor.ref.json").write_text('{"numeric_task_id":7}')
            calls = []
            status = {"tasks": {"7": {
                "id": 7, "label": "delegate:" + suite.root_id + ":" + suite.task_id,
                "status": {"Done": {"result": "Success"}},
            }}}

            def canonical(owner, _status):
                return owner.numbers.get("native") == 7

            def retain(owner):
                if not owner.failure_queue_finished(status):
                    return False
                calls.append("shutdown")
                return True

            def terminal():
                calls.append("terminal")

            with patch.object(NativeTaskOps, "failure_queue_finished", autospec=True, side_effect=canonical), \
                    patch.object(native.ProofGatedTaskOps, "retain_failure_ownership", autospec=True, side_effect=retain), \
                    patch.object(suite, "validate_events", side_effect=AssertionError("unrelated event oracle failure")), \
                    patch.object(suite, "validate_terminal", side_effect=terminal):
                suite.native_terminal_proven = False
                self.assertTrue(suite.retained_failure_cleanup())
            self.assertEqual(suite.native_job["id"], 7)
            self.assertEqual(calls, ["terminal", "shutdown"])

    def test_finish_does_not_publish_success_when_private_root_deletion_fails(self):
        with tempfile.TemporaryDirectory(prefix="supervisor-finish-delete-error-") as directory:
            root = Path(directory)
            suite = native.NativeSuite.__new__(native.NativeSuite)
            suite.base = root / "private"
            suite.base.mkdir()
            owner = native.DirectoryOwner()
            suite.owned_directories = (owner.adopt_created(
                "native supervisor", suite.base, root),)
            track_directory_pins(self, suite.owned_directories)
            suite.output = root / "output"
            suite.output.mkdir()
            suite.root = root / "task-root"
            suite.task_id = "b" * 32
            suite.root_id = "a" * 32
            suite.task_dir = root / "task"
            suite.task_dir.mkdir()
            (suite.task_dir / "supervisor.ref.json").write_text('{"numeric_task_id": 7}')
            (suite.task_dir / "outcome.json").write_text('{"verdict": "committed"}')
            (suite.task_dir / "provider.exit").write_text('{}')
            suite.profile = root / "profile"
            suite.provider_config = root / "provider-config"
            suite.provider = root / "provider"
            suite.work = root / "work"
            for path in (suite.profile, suite.provider_config, suite.provider, suite.work):
                path.write_text("fixture")
            suite.daemon = SimpleNamespace(
                pid=17,
                result={"exit_code": 0},
                poll=lambda: None,
                wait=lambda *_args, **_kwargs: None,
            )
            self.enterContext(patch.object(suite, "processes", SimpleNamespace(drain=lambda **_kwargs: []), create=True))
            suite.case_ids = []
            suite.native_terminal_proven = False
            suite.shutdown_gate = False

            class JsonResult:
                def __init__(self, value):
                    self.value = value

                def json(self):
                    return self.value

            job = {
                "id": 7,
                "label": "delegate:" + suite.root_id + ":" + suite.task_id,
                "status": {"Done": {"result": "Success"}},
            }

            def client(_name, operation):
                if operation == ["status", "--json"]:
                    return JsonResult({"tasks": {"7": job}})
                if operation == ["shutdown"]:
                    return JsonResult({})
                raise AssertionError("unexpected client operation")

            suite.client = Mock(side_effect=client)
            suite.validate_events = Mock(return_value=None)
            suite.cli = Mock(side_effect=lambda *_args: JsonResult({"outcome": {"verdict": "committed"}}))
            suite.take_provider_workspace_offline = Mock(return_value=None)

            with patch.object(native.shutil, "copytree"), \
                    patch.object(native, "rollback_owned_directories",
                                 side_effect=OSError("injected private root deletion failure")):
                with self.assertRaisesRegex(OSError, "private root deletion failure"):
                    suite.finish()

            self.assertFalse((suite.output / "success.json").exists())

    def test_taking_workspace_offline_consumes_its_owner_token(self):
        with tempfile.TemporaryDirectory(prefix="supervisor-workspace-offline-") as directory:
            root = Path(directory)
            suite = native.NativeSuite.__new__(native.NativeSuite)
            suite.work = root / "work"
            owner = native.DirectoryOwner()
            owner.create("workspace", suite.work, root)
            retained = owner.create("retained", root / "retained", root)
            suite.owned_directories = owner.transfer()

            suite.take_provider_workspace_offline()

            self.assertFalse(suite.work.exists())
            self.assertEqual(suite.owned_directories, (retained,))
            native.rollback_owned_directories(suite.owned_directories)

    def test_failure_cleanup_exceptions_still_observe_processes_and_write_evidence(self):
        with tempfile.TemporaryDirectory(prefix="supervisor-failure-cleanup-error-") as directory:
            root = Path(directory)
            suite = self.suite()
            suite.base = root / "private"
            suite.output = root / "output"
            suite.output.mkdir()
            suite.daemon = SimpleNamespace(
                pid=17, result={"exit_code": None}, poll=lambda: None,
            )
            drain = Mock(return_value=[])
            suite.processes = SimpleNamespace(drain=drain)
            suite.shutdown_gate = False
            suite.setup = lambda: None
            suite.start_daemon = lambda: None

            def fail_dispatch():
                raise RuntimeError("primary supervisor failure")

            suite.dispatch_and_observe = fail_dispatch
            suite.retained_failure_cleanup = Mock(
                side_effect=RuntimeError("retained cleanup failed"))
            suite.retain_unknown_failure_ownership = Mock(
                side_effect=RuntimeError("unknown retention failed"))

            with self.assertRaisesRegex(RuntimeError, "primary supervisor failure"):
                suite.run()

            suite.retained_failure_cleanup.assert_called_once_with()
            suite.retain_unknown_failure_ownership.assert_called_once_with()
            drain.assert_called_once_with(timeout=0, exclude=(suite.daemon,))
            receipt = native.read_json(suite.output / "failure.json")
            self.assertFalse(receipt["natural_failure_cleanup"])
            self.assertIn("retained cleanup failed", receipt["failure_cleanup_error"])
            self.assertIn("unknown retention failed", receipt["failure_cleanup_error"])

    def test_failure_proof_rejects_unknown_or_incomplete_dispatch(self):
        suite = self.suite()
        suite.admitted = False
        self.assertFalse(suite.failure_terminal_proof())

        suite.admitted = True
        with tempfile.TemporaryDirectory() as directory:
            suite.task_dir = Path(directory)
            self.assertFalse(suite.failure_terminal_proof())

    def test_failure_proof_accepts_no_dispatch_without_task_records(self):
        suite = self.suite()
        suite.dispatch_attempted = False
        self.assertTrue(suite.failure_terminal_proof())


if __name__ == "__main__":
    unittest.main()
