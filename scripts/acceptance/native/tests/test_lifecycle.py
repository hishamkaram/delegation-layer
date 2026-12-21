"""Exercise native owner registration, rollback and failure cleanup."""

from argparse import Namespace
from pathlib import Path
import tempfile
import unittest
from types import SimpleNamespace
from unittest.mock import Mock, patch
import sys

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.directories import operations as directories_operations
from scripts.acceptance.native.tests.support import adjacent_runner_bundle
from scripts.acceptance.testing.resources import track_directory_pins
from scripts.acceptance.native import workflow as gate
from scripts.acceptance.native.task_ops import ModelDiscoveryCleanupOps
from scripts.acceptance.native.task_ops import NativeAcceptanceTaskOps
from scripts.acceptance.tasks.operations import NativeTaskOps
from scripts.acceptance.processes.operations import Processes
from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.evidence.files import write_json
from scripts.acceptance.native import lifecycle as lifecycle_impl
from scripts.acceptance.processes import operations as processes_impl
from scripts.acceptance.supervisor.runner_layout import BUNDLE_RUNNER


class NativeAcceptanceOracleTests(unittest.TestCase):
    def test_failure_cleanup_delegates_retention_with_owned_state(self):
        root = "a" * 32
        task = "b" * 32
        config = Path("/fixture/pueue.yml")
        daemon = object()
        calls = []
        operation = object.__new__(gate.NativeAcceptance)
        operation.closed = False
        operation.root_id = None
        operation.config = config
        operation.daemon = daemon
        operation.tasks = {}
        operation.numeric_ids = {}

        def bind_supervisor(bound_config, bound_daemon):
            calls.append(("bind", bound_config, bound_daemon))

        def retain_failure_ownership():
            calls.append(("retain", operation.ops.root_id, dict(operation.tasks),
                          dict(operation.numeric_ids)))
            return True

        self.enterContext(patch.object(operation, "ops", SimpleNamespace(
            root_id=root,
            tasks={"fresh": task},
            labels={"fresh": f"delegate:{root}:{task}"},
            numbers={"fresh": 7},
            dispatch_attempts={task},
            bind_supervisor=bind_supervisor,
            retain_failure_ownership=retain_failure_ownership,
        ), create=True))

        self.assertTrue(operation.safe_shutdown())
        self.assertTrue(operation.closed)
        self.assertEqual(calls, [("bind", config, daemon),
                                 ("retain", root, {"fresh": task}, {task: 7})])

    def test_failure_cleanup_refuses_unknown_queue_when_shared_retention_refuses(self):
        operation = object.__new__(gate.NativeAcceptance)
        operation.closed = False
        operation.root_id = None
        operation.config = Path("/fixture/pueue.yml")
        operation.daemon = object()
        operation.tasks = {}
        operation.numeric_ids = {}
        retained = []
        self.enterContext(patch.object(operation, "ops", SimpleNamespace(
            root_id=None,
            tasks={}, labels={}, numbers={}, dispatch_attempts=set(),
            bind_supervisor=lambda *_args: None,
            retain_failure_ownership=lambda: retained.append(True) or False,
        ), create=True))

        self.assertFalse(operation.safe_shutdown())
        self.assertEqual(retained, [True])
        self.assertFalse(operation.closed)

    def test_native_lifecycle_owner_adopts_daemon_before_started_receipt_failure(self):
        with tempfile.TemporaryDirectory(prefix="native-owner-receipt-unit-") as directory:
            root = Path(directory)
            cwd = root / "cwd"
            cwd.mkdir()

            class FakePopen:
                def __init__(self, *_args, **_kwargs):
                    self.pid = 702
                    self.returncode = None

                def poll(self):
                    return self.returncode

                def wait(self):
                    return self.returncode

            original_write_json = processes_impl.write_json

            def fail_started(path, *args, **kwargs):
                if Path(path).name == "started.json":
                    raise OSError("injected started receipt failure")
                return original_write_json(path, *args, **kwargs)

            operation = object.__new__(gate.NativeAcceptance)
            operation.daemon = None
            processes = Processes(root / "processes", {"PATH": "/usr/bin"})
            track_directory_pins(self, (processes.capture_root,))
            with patch.object(processes_impl.subprocess, "Popen", FakePopen), \
                    patch.object(processes_impl, "write_json", side_effect=fail_started):
                with self.assertRaisesRegex(OSError, "started receipt"):
                    processes.start("pueued", ["/bin/sh"], cwd,
                                    on_spawned=operation._adopt_daemon)

            daemon = processes.entries[0]
            self.assertIs(operation.daemon, daemon)
            self.assertEqual(daemon.pid, 702)
            child = daemon.process
            if child is None:
                self.fail("the adopted daemon must retain its child handle")
            child.returncode = 0
            daemon.poll()

    def test_failure_cleanup_shuts_down_daemon_adopted_before_transfer_failure(self):
        with tempfile.TemporaryDirectory(prefix="native-owner-transfer-unit-") as directory:
            root = Path(directory)
            launched = []

            class FakePopen:
                """Finite pueue fixture: status is empty, shutdown ends the daemon."""

                def __init__(self, argv, **kwargs):
                    self.argv = list(argv)
                    self.pid = 704 + len(launched)
                    self.returncode = None if self.argv[1:] == ["-c", str(config)] else 0
                    if self.argv[-2:] == ["status", "--json"]:
                        kwargs["stdout"].write(b'{"tasks": {}, "groups": {}}\n')
                        kwargs["stdout"].flush()
                    if self.argv[-1:] == ["shutdown"]:
                        launched[0].returncode = 0
                    launched.append(self)

                def poll(self):
                    return self.returncode

                def wait(self):
                    return self.returncode

            operation = object.__new__(gate.NativeAcceptance)
            operation.daemon = None
            operation.closed = False
            operation.root_id = None
            operation.tasks = {}
            operation.numeric_ids = {}
            operation.scenario = "read-only"
            # Invocation receipts digest argv[0]; the fake never executes it.
            operation.delegate = operation.runner = Path("/bin/sh")
            operation.pueue = operation.pueued = Path("/bin/sh")
            operation.base = root / "base"
            operation.state = operation.base / "state"
            operation.state.mkdir(parents=True)
            operation.models_state = operation.base / "models-state"
            operation.models_state.mkdir()
            operation.output = root / "evidence"
            operation.output.mkdir()
            config = operation.config = operation.base / "pueue.yml"
            operation.processes = Processes(root / "processes", {"PATH": "/usr/bin"})
            track_directory_pins(self, (operation.processes.capture_root,))
            operation.provider = "codex:exec"
            operation.ops = NativeAcceptanceTaskOps(operation)
            # A regressed cleanup reports expiry promptly instead of retaining.
            operation.ops.watch_seconds = 2
            with patch.object(processes_impl.subprocess, "Popen", FakePopen):
                with patch.object(processes_impl.DirectoryOwner, "transfer_child_to",
                                  side_effect=OSError("injected transfer failure")), \
                        self.assertRaisesRegex(OSError, "transfer failure"):
                    operation.processes.start(
                        "pueued", [operation.pueued, "-c", operation.config], operation.base,
                        on_spawned=operation._adopt_daemon)
                self.assertEqual(len(operation.processes.entries), 1)
                daemon = operation.processes.entries[0]
                self.assertIs(operation.daemon, daemon)
                self.assertIsNone(daemon.poll())

                self.assertTrue(operation.safe_shutdown())

            self.assertTrue(operation.closed)
            self.assertIs(operation.ops.daemon, daemon)
            self.assertTrue(operation.ops.closed)
            self.assertEqual([process.argv[1:] for process in launched], [
                ["-c", str(config)],
                ["-c", str(config), "status", "--json"],
                ["-c", str(config), "shutdown"],
            ])
            self.assertTrue(daemon.result["natural_wait"])
            self.assertEqual(daemon.result["exit_code"], 0)
            self.assertEqual(operation.processes.pending(), [])

    def test_cleanup_stays_open_until_every_owned_process_exits_naturally(self):
        with tempfile.TemporaryDirectory(prefix="native-natural-exit-unit-") as directory:
            root = Path(directory)
            cwd = root / "cwd"
            cwd.mkdir()

            class FakePopen:
                def __init__(self, *_args, **_kwargs):
                    self.pid = 703
                    self.returncode = None

                def poll(self):
                    return self.returncode

                def wait(self):
                    return self.returncode

            operation = object.__new__(gate.NativeAcceptance)
            operation.daemon = None
            operation.closed = False
            operation.processes = Processes(root / "processes", {"PATH": "/usr/bin"})
            track_directory_pins(self, (operation.processes.capture_root,))
            with patch.object(processes_impl.subprocess, "Popen", FakePopen):
                process = operation.processes.start("pueued", ["/bin/sh"], cwd)

            self.assertFalse(operation.safe_shutdown())
            self.assertFalse(operation.closed)
            process.process.returncode = 0
            self.assertTrue(operation.safe_shutdown())
            self.assertTrue(operation.closed)

    def test_constructor_rolls_back_only_the_roots_created_before_failure(self):
        with tempfile.TemporaryDirectory(prefix="native-constructor-rollback-unit-") as directory:
            root = Path(directory)
            output = root / "evidence"
            output.mkdir()
            home = root / "home"
            live_parent = home / "delegation-layer-live"
            live_parent.mkdir(parents=True)
            sentinel = live_parent / "preexisting"
            sentinel.write_text("keep")
            delegate, runner = adjacent_runner_bundle(root)
            args = Namespace(
                provider="pi:json", mode="read-only", scenario="read-only",
                discover_models=False, output=str(output), delegate=str(delegate),
                runner=str(runner), pueue="/bin/sh", pueued="/bin/sh",
                provider_executable="/bin/sh", model=None, effort=None,
            )
            original_mkdir = Path.mkdir

            def fail_workspace(path, *mkdir_args, **mkdir_kwargs):
                if path.name == "workspace":
                    raise OSError("injected constructor failure")
                return original_mkdir(path, *mkdir_args, **mkdir_kwargs)

            with patch.object(Path, "home", return_value=home), \
                    patch.object(gate, "reject_tmp"), \
                    patch.object(gate, "require_discovery"), \
                    patch.object(lifecycle_impl, "require_native_cleanup_observers", return_value=root), \
                    patch.object(Path, "mkdir", new=fail_workspace):
                with self.assertRaisesRegex(OSError, "constructor failure"):
                    gate.NativeAcceptance(args)

            self.assertEqual(sentinel.read_text(), "keep")
            self.assertEqual(list(live_parent.iterdir()), [sentinel])

    def test_constructor_rolls_back_base_when_mkdir_fails_after_creation(self):
        with tempfile.TemporaryDirectory(prefix="native-constructor-base-rollback-unit-") as directory:
            root = Path(directory)
            output = root / "evidence"
            output.mkdir()
            home = root / "home"
            args = Namespace(
                provider="pi:json", mode="read-only", scenario="read-only",
                discover_models=False, output=str(output), delegate="/bin/sh",
                runner="/bin/sh", pueue="/bin/sh", pueued="/bin/sh",
                provider_executable="/bin/sh", model=None, effort=None,
            )
            with patch.object(Path, "home", return_value=home), \
                    patch.object(gate, "reject_tmp"), \
                    patch.object(gate, "require_discovery"), \
                    patch.object(lifecycle_impl, "require_native_cleanup_observers", return_value=root), \
                    patch.object(gate.NativeAcceptance, "_initialize_runtime_roots",
                                 side_effect=OSError("injected runtime setup failure")):
                with self.assertRaisesRegex(OSError, "runtime setup failure"):
                    gate.NativeAcceptance(args)

            self.assertTrue((home / "delegation-layer-live").is_dir())
            self.assertEqual(list((home / "delegation-layer-live").iterdir()), [])

    def test_failure_diagnostics_do_not_skip_shutdown_or_finalization(self):
        with tempfile.TemporaryDirectory(prefix="native-finalize-call-unit-") as directory:
            root = Path(directory)
            output = root / "evidence"
            output.mkdir()
            owner = directories_operations.DirectoryOwner()
            base = owner.create("acceptance root", root / "private", root)
            raw = owner.create("raw process captures", output / "processes", output)
            operation = object.__new__(gate.NativeAcceptance)
            operation.success_candidate = None
            operation.closed = False
            operation.output = output
            operation.base = base.directory
            operation.base_parent = root
            operation.state = base.directory / "state"
            operation.workspace = base.directory / "workspace"
            operation.owned_directories = (base, raw)
            track_directory_pins(self, operation.owned_directories)
            self.enterContext(patch.object(operation, "processes", SimpleNamespace(capture_root=raw), create=True))
            calls = []
            operation._write_failure_diagnostics = Mock(side_effect=lambda: calls.append("diagnostics") or False)
            operation.safe_shutdown = Mock(side_effect=lambda: calls.append("shutdown") or False)
            with patch.object(lifecycle_impl, "finalize_acceptance_artifacts", return_value=False) as finalize:
                self.assertFalse(operation.finalize(False))
            self.assertEqual(calls, ["diagnostics", "shutdown"])
            finalize.assert_called_once_with(
                operation.output, False, (base, raw), False,
                remove_failed_process_captures=False,
                raw_process_captures_token=raw,
                retained_owned_directories=(base, raw),
            )

    def test_cleanup_removes_closed_owned_base_and_preserves_evidence(self):
        with tempfile.TemporaryDirectory(prefix="native-cleanup-unit-") as directory:
            root = Path(directory)
            operation = object.__new__(gate.NativeAcceptance)
            operation.success_candidate = None
            operation.base_parent = root / "delegation-layer-live"
            operation.base = operation.base_parent / "run"
            operation.state = operation.base / "state"
            operation.workspace = operation.base / "workspace"
            operation.output = root / "evidence"
            operation.output.mkdir()
            owner = directories_operations.DirectoryOwner()
            base_parent = owner.create("acceptance base parent", operation.base_parent, root)
            base_token = owner.create("acceptance base", operation.base, operation.base_parent)
            raw_token = owner.create("raw process captures", operation.output / "processes", operation.output)
            operation.owned_directories = (base_parent, base_token, raw_token)
            track_directory_pins(self, operation.owned_directories)
            self.enterContext(patch.object(operation, "processes", SimpleNamespace(capture_root=raw_token), create=True))
            (operation.base / "state").mkdir()
            (operation.base / "state" / "record").write_text("disposable")
            operation.closed = True
            operation.success_receipt = {"gate": "acceptance-native", "status": "passed"}

            self.assertTrue(operation.finalize(True))

            self.assertFalse(operation.base.exists())
            self.assertFalse(operation.base_parent.exists())
            self.assertEqual(read_json(operation.output / "success-candidate.json"),
                             operation.success_receipt)
            receipt = read_json(operation.output / "cleanup.json")
            self.assertEqual(receipt["status"], "removed")
            self.assertTrue(receipt["supervisor_shutdown_observed"])

    def test_cleanup_retains_unclosed_owned_base(self):
        with tempfile.TemporaryDirectory(prefix="native-cleanup-unit-") as directory:
            root = Path(directory)
            operation = object.__new__(gate.NativeAcceptance)
            operation.success_candidate = None
            operation.base_parent = root / "delegation-layer-live"
            operation.base = operation.base_parent / "run"
            operation.state = operation.base / "state"
            operation.workspace = operation.base / "workspace"
            operation.output = root / "evidence"
            operation.output.mkdir()
            owner = directories_operations.DirectoryOwner()
            base_parent = owner.create("acceptance base parent", operation.base_parent, root)
            base_token = owner.create("acceptance base", operation.base, operation.base_parent)
            raw_token = owner.create("raw process captures", operation.output / "processes", operation.output)
            operation.owned_directories = (base_parent, base_token, raw_token)
            track_directory_pins(self, operation.owned_directories)
            self.enterContext(patch.object(operation, "processes", SimpleNamespace(capture_root=raw_token), create=True))
            operation.closed = False

            self.assertFalse(operation.finalize(False))

            self.assertTrue(operation.base.is_dir())
            receipt = read_json(operation.output / "cleanup.json")
            self.assertEqual(receipt["status"], "retained")
            self.assertFalse(receipt["supervisor_shutdown_observed"])

    def test_cleanup_preserves_preexisting_raw_process_captures(self):
        with tempfile.TemporaryDirectory(prefix="native-preexisting-captures-unit-") as directory:
            root = Path(directory)
            operation = object.__new__(gate.NativeAcceptance)
            operation.success_candidate = None
            operation.base_parent = root / "delegation-layer-live"
            operation.base = operation.base_parent / "run"
            operation.output = root / "evidence"
            operation.base_parent.mkdir()
            operation.output.mkdir()
            owner = directories_operations.DirectoryOwner()
            base_token = owner.create("acceptance base", operation.base, operation.base_parent)
            track_directory_pins(self, (base_token,))
            captures = operation.output / "processes"
            captures.mkdir()
            sentinel = captures / "keep.txt"
            sentinel.write_text("pre-existing capture")
            operation.owned_directories = (base_token,)
            self.enterContext(patch.object(operation, "processes", SimpleNamespace(capture_root=None), create=True))
            operation.closed = True
            operation.success_receipt = {"gate": "acceptance-native", "status": "passed"}

            self.assertFalse(operation.finalize(True))

            self.assertTrue(sentinel.is_file())
            self.assertEqual(sentinel.read_text(), "pre-existing capture")
            self.assertFalse((operation.output / "cleanup.json").exists())

    def test_model_discovery_failure_cleanup_tracks_its_inspection_root(self):
        with tempfile.TemporaryDirectory(prefix="native-model-cleanup-unit-") as directory:
            root = Path(directory)
            models_state = root / "models-state"
            models_state.mkdir()
            write_json(models_state / "root.json", {"root_id": "c" * 32})
            task_id = "d" * 32
            (models_state / "inspections" / task_id).mkdir(parents=True)
            operation = object.__new__(gate.NativeAcceptance)
            self.enterContext(patch.object(operation, "processes", SimpleNamespace(), create=True))
            operation.delegate = root / "delegate"
            operation.runner = root / "runner"
            operation.pueue = root / "pueue"
            operation.models_state = models_state
            operation.output = root / "output"
            operation.model_discovery_task_id = None
            operation.models_root_id = None
            self.enterContext(patch.object(operation, "ops", SimpleNamespace(managed_runner=True, runner_placement=BUNDLE_RUNNER), create=True))
            cleanup = ModelDiscoveryCleanupOps(operation)
            self.assertEqual((cleanup.managed_runner, cleanup.runner_placement), (True, BUNDLE_RUNNER))
            status: dict[str, object] = {"tasks": {}, "groups": {}}
            with patch.object(NativeTaskOps, "failure_queue_finished", return_value=True):
                self.assertTrue(cleanup.failure_queue_finished(status))
            self.assertEqual(cleanup.root_id, "c" * 32)
            self.assertEqual(cleanup.dispatch_attempts, {task_id})
            self.assertEqual(cleanup.inspection_attempts, {task_id})

    def test_model_discovery_failure_cleanup_uses_model_owner(self):
        with tempfile.TemporaryDirectory(prefix="native-model-owner-unit-") as directory:
            root = Path(directory)
            operation = object.__new__(gate.NativeAcceptance)
            operation.closed = False
            operation.discover_models_only = True
            operation.root_id = None
            operation.config = root / "pueue.yml"
            operation.daemon = object()
            operation.models_state = root / "models-state"
            operation.output = root / "output"
            operation.delegate = root / "delegate"
            operation.runner = root / "runner"
            operation.pueue = root / "pueue"
            self.enterContext(patch.object(operation, "processes", SimpleNamespace(), create=True))
            operation.tasks = {}
            operation.numeric_ids = {}

            def unexpected_owner(*_args):
                raise AssertionError("ordinary cleanup owner was selected")

            self.enterContext(patch.object(operation, "ops", SimpleNamespace(
                root_id=None, tasks={}, labels={}, numbers={}, dispatch_attempts=set(),
                managed_runner=True, runner_placement=BUNDLE_RUNNER,
                bind_supervisor=unexpected_owner, retain_failure_ownership=unexpected_owner,
            ), create=True))
            with patch.object(ModelDiscoveryCleanupOps, "retain_failure_ownership",
                              return_value=True) as retain:
                self.assertTrue(operation.safe_shutdown())
            retain.assert_called_once()
            self.assertTrue(operation.closed)
