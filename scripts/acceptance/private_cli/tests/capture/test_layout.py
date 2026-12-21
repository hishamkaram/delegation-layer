"""Private control captures stay out of the provider ancestor base across every composition.

The real fixture setup, directory owner, capture writer and finalizer run here.
Only external process responses are faked: a finite fake Delegate CLI, or a
finite child that prints the response a patched control step would read. The
base is an ancestor of the provider execution views, so a capture must never
add an entry directly beneath it.
"""

import ast
import hashlib
import json
import os
from pathlib import Path
import stat
import subprocess
import sys
import tempfile
import time
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch

from scripts.acceptance.testing.resources import DirectoryPinOwner
from scripts.acceptance.private_cli.tests.capture.roots import exception_capture_paths
from scripts.acceptance.private_cli.fixture.tests.installation import materialize_candidate_pair
from scripts.acceptance.private_cli.fixture.tests.installation import materialize_supervisor_pair
from scripts.acceptance.private_cli.fixture.tests.installation import ready_path
from scripts.acceptance.evidence.encoding import canonical_go_json
from scripts.acceptance.private_cli import installation as installation
from scripts.acceptance.private_cli.capacity import entry as capacity_entry
from scripts.acceptance.private_cli.contention import controls as contention_controls
from scripts.acceptance.private_cli import finalization as finalization
from scripts.acceptance.private_cli.fixture import setup as fixture_setup
from scripts.acceptance.private_cli.wrappers import install as wrapper_install
from scripts.acceptance.private_cli.handoff import workflow as handoff
from scripts.acceptance.private_cli import initial as initial
from scripts.acceptance.private_cli import legacy as legacy
from scripts.acceptance.private_cli import scenario_entry as scenario_entry
from scripts.acceptance.private_cli import supervisor as supervisor
from scripts.acceptance.private_cli.upgrade import history as upgrade_history
from scripts.acceptance.private_cli.upgrade import pending as upgrade_pending
from scripts.acceptance.private_cli.upgrade import recovery as upgrade_recovery
from scripts.acceptance.private_cli.capture import run_captured_command
from scripts.acceptance.private_cli.configuration import EXTERNAL_INSPECTION_HANDOFF_SCENARIO
from scripts.acceptance.private_cli.configuration import SUPERVISOR_UPGRADE_RECOVERY_SCENARIO
from scripts.acceptance.private_cli.fixture.lifetime import FixtureLifetime
from scripts.acceptance.private_cli.fixture.lifetime import PredecessorCleanup
from scripts.acceptance.private_cli.fixture.lifetime import SupervisorCleanup
from scripts.acceptance.private_cli.receipt import AcceptanceReceipt
from scripts.acceptance.private_cli.wrappers.calls import wrapper_call_records


EXTERNAL_OBSERVATION_PHASE = "external-supervisor-observation"
COMPOSITION_MODULES = (initial, capacity_entry, legacy, scenario_entry, finalization, contention_controls)
SLOW_TASK = "f" * 32
FAKE_DELEGATE = """#!{python}
import json, sys, time
args = sys.argv[1:]
command = next(name for name in ("dispatch", "status", "collect", "models", "supervisor") if name in args)
if command == "dispatch":
    response = {{"task_id": args[args.index("--id") + 1], "task_record": "created", "admission": "admitted",
                "root_id": "r" * 32}}
elif command == "status":
    response = {{"task_id": args[args.index("status") + 1], "root_id": "r" * 32}}
    if response["task_id"] == "{slow}":
        time.sleep(30)
elif command == "collect":
    response = {{"outcome": {{"verdict": "committed"}}}}
elif command == "supervisor":
    response = {{"supervisor_control": {{"state": "migrated", "next_action": "retry_dispatch"}}}}
else:
    response = {{"status": "available", "models": [{{"id": "openai/gpt-4.1"}}]}}
sys.stdout.write(json.dumps(response, sort_keys=True))
"""


def capture_files(base):
    return sorted(path for path in base.rglob("capture-*") if path.suffix in (".stdout", ".stderr"))


def fake_control(capture_root, response):
    """Answer one control step through the real capture owner with a finite external process."""
    payload = json.dumps(response, sort_keys=True)
    completed = run_captured_command(
        [sys.executable, "-I", "-c", "import sys; sys.stdout.write(sys.argv[1])", payload],
        {"PATH": "/usr/bin:/bin"},
        10,
        capture_root=capture_root,
    )
    if completed.returncode != 0 or completed.stdout != payload.encode():
        raise RuntimeError("fake control response was not captured exactly")
    return json.loads(completed.stdout)


def exited_pid():
    process = subprocess.Popen([sys.executable, "-I", "-c", "pass"])
    process.wait(timeout=10)
    return process.pid


def pid_fallback(capture_root):
    """Run the real shutdown PID-presence fallback for an exited daemon through the given capture owner."""
    if not supervisor.private_daemon_process_gone(exited_pid(), time.monotonic() + 10, capture_root=capture_root):
        raise RuntimeError("exited fixture PID was not observed gone")


# Unchanged committed-history stub: one canonical record, no closure memo.
STUB_HISTORY = {"brief.md": {"bytes": 1, "sha256": "0" * 64}}


class CaptureLayoutCase(unittest.TestCase):
    """A fake home and fake binaries around the real private fixture setup."""

    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="delegate-capture-layout-")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name).resolve()
        self.home = self.root / "home"
        self.home.mkdir()
        self.binaries = {}
        for name in ("delegate", "runner", "pueue", "pueued"):
            binary = self.root / ("fake-" + name)
            if name == "delegate":
                binary.write_text(FAKE_DELEGATE.format(python=sys.executable, slow=SLOW_TASK))
            else:
                binary.write_text("#!/bin/sh\nexit 0\n")
            binary.chmod(0o755)
            self.binaries[name] = binary
        self.responses = self.root / "responses"
        self.receipt = AcceptanceReceipt(self.root / "receipt.json", 1, 1, {})
        self.lifetime = FixtureLifetime(DirectoryPinOwner(self), DirectoryPinOwner(self))
        def build(source, destination):
            materialize_candidate_pair(source, destination, FAKE_DELEGATE.format(python=sys.executable, slow=SLOW_TASK))
        self.enterContext(patch.object(installation, "build_candidate_pair", side_effect=build))
        self.enterContext(patch.object(installation, "install_supervisor_pair", side_effect=materialize_supervisor_pair))
        self.enterContext(patch.object(wrapper_install, "install_supervisor_pair", side_effect=materialize_supervisor_pair))

    def arguments(self, scenario="capacity"):
        return SimpleNamespace(
            scenario=scenario, noexec_state_parent=None, upgraded_delegate=None, upgraded_runner=None,
            source_root=installation.REPOSITORY, upgraded_source_root=None,
            parallel_tasks=1, runtime_only=True, output=self.root / "receipt.json", **self.binaries,
        )

    def prepare(self, scenario="capacity"):
        with patch.object(Path, "home", return_value=self.home):
            return fixture_setup.prepare_fixture(
                self.arguments(scenario), "n" * 32, False, self.lifetime, self.responses, self.receipt,
            )

    def observe_primary(self, task_id: str, deadline: float) -> str:
        observer = self.lifetime.primary_observer
        if observer is None:
            self.fail("the prepared capacity fixture must bind its primary observer")
        return observer(task_id, deadline)

    def base_entries(self):
        return frozenset(path.name for path in ready_path(self.lifetime.base).iterdir())

    def assert_captures_outside_base(self, before, expected_count, designed=frozenset()):
        """Every new capture lives in one owned child of base; base gains only its designed entries."""
        base = ready_path(self.lifetime.base)
        added = capture_files(base)
        self.assertEqual(self.base_entries() - before, designed)
        self.assertEqual([path for path in added if path.parent == base], [])
        self.assertEqual(len(added), expected_count)
        parents = {path.parent for path in added}
        self.assertEqual(len(parents), 1)
        (directory,) = parents
        self.assertEqual(directory.parent, base)
        self.assertNotIn(directory.name, designed)
        for path in added:
            self.assertEqual(stat.S_IMODE(path.lstat().st_mode), 0o600)
            self.assertTrue(stat.S_ISREG(path.lstat().st_mode))
        return directory, added


class CompositionCaptureRootTests(CaptureLayoutCase):
    def test_no_composition_forwards_the_root_token_as_capture_authority(self):
        for module in COMPOSITION_MODULES:
            tree = ast.parse(Path(module.__file__).read_text(encoding="utf-8"))
            forwarded = [
                keyword.lineno
                for node in ast.walk(tree)
                if isinstance(node, ast.Call)
                for keyword in node.keywords
                if keyword.arg == "capture_root"
                and isinstance(keyword.value, ast.Attribute)
                and keyword.value.attr == "base_token"
            ]
            with self.subTest(module=module.__name__):
                self.assertEqual(forwarded, [])

    def test_repeated_initial_controls_capture_two_exact_private_files_per_invocation_outside_base(self):
        fixture = self.prepare()
        before = self.base_entries()
        for repetition in (1, 2):
            initial.dispatch_initial_task(self.arguments(), fixture, self.lifetime, self.responses, self.receipt)
            directory, added = self.assert_captures_outside_base(before, 6 * repetition)
        stdout = [json.loads(path.read_bytes()) for path in added if path.suffix == ".stdout"]
        self.assertEqual(sum("admission" in response for response in stdout), 2)
        self.assertEqual(sum(response == {"outcome": {"verdict": "committed"}} for response in stdout), 2)
        self.assertEqual(sorted(response["task_id"] for response in stdout if set(response) == {"task_id", "root_id"}),
                         sorted(self.lifetime.attempted_task_ids))
        self.assertEqual([path.read_bytes() for path in added if path.suffix == ".stderr"], [b""] * 6)
        self.assertEqual(sorted(path.name for path in self.responses.iterdir()),
                         ["collect-initial.json", "dispatch-initial.json", "status-initial.json"])

    def test_legacy_models_and_capacity_observations_capture_outside_base(self):
        fixture = self.prepare()
        before = self.base_entries() - {"old"}
        legacy.complete_legacy_package_removal(
            fixture, SimpleNamespace(models_args=["--root", str(fixture.state), "models", "--json"]),
            self.lifetime, self.responses,
        )
        self.assert_captures_outside_base(before, 2)

        def upgrade(*, capture_root, **_options):
            self.assertEqual(self.observe_primary("1" * 32, time.monotonic() + 10), "r" * 32)
            return [], 0

        with patch.object(capacity_entry, "LockedReleaseGate"), \
                patch.object(capacity_entry, "pueue_snapshot",
                             side_effect=lambda *_a, capture_root, **_k: fake_control(
                                 capture_root, {"groups": {"default": {"parallel_tasks": 0}}})), \
                patch.object(capacity_entry, "verify_current_installation_upgrade", side_effect=upgrade), \
                patch.object(capacity_entry, "shutdown_terminal_private_supervisor",
                             side_effect=lambda *_a, capture_root, **_k: pid_fallback(capture_root)), \
                patch.object(capacity_entry, "record_capacity_scenario"):
            capacity_entry.run_capacity_scenario(
                args=self.arguments(), dispatch_workers=1, lease_nonce="n" * 32, lifetime=self.lifetime,
                response_directory=self.responses, run_receipt=self.receipt, fixture=fixture,
                initial=SimpleNamespace(initial_pair_directory=self.root),
            )
        directory, _ = self.assert_captures_outside_base(before, 8)
        with self.assertRaises(subprocess.TimeoutExpired) as raised:
            self.observe_primary(SLOW_TASK, time.monotonic() + 1)
        directory, added = self.assert_captures_outside_base(before, 10)
        self.assertEqual({Path(path) for path in exception_capture_paths(raised.exception)} - set(added), set())
        self.assertEqual({Path(path).parent for path in exception_capture_paths(raised.exception)}, {directory})
        receipts = sorted(directory.glob("disposal-status-%s-*.json" % SLOW_TASK))
        self.assertEqual(len(receipts), 1)
        self.assertEqual(json.loads(receipts[0].read_text())["capture_paths"],
                         list(exception_capture_paths(raised.exception)))
        self.assertEqual(sorted(ready_path(self.lifetime.base).glob("disposal-status-*")), [])

    def test_stop_and_modern_shutdown_pid_fallback_capture_outside_base(self):
        fixture = self.prepare()
        before = self.base_entries()
        with patch.object(scenario_entry, "run_default_stop_acceptance",
                          side_effect=lambda *, capture_root, **_k: fake_control(capture_root, {"stop": "ok"})):
            fixture.old_daemon_marker.write_text("started\n")
            scenario_entry.run_stop_scenario("n" * 32, self.lifetime, self.responses, self.receipt, fixture)
        designed = frozenset({fixture.old_daemon_marker.name})
        self.assert_captures_outside_base(before, 2, designed)
        with patch.object(contention_controls, "run_modern_binary_contention", return_value={"modern": True}), \
                patch.object(contention_controls, "select_installation"), \
                patch.object(contention_controls, "shutdown_terminal_private_supervisor",
                             side_effect=lambda *_a, capture_root, **_k: pid_fallback(capture_root)):
            contention_controls.run_prepared_modern_contention(
                self.lifetime, fixture, self.responses, self.receipt
            )
        self.assert_captures_outside_base(
            before, 4, designed | {"modern-controls", "modern-processes"}
        )

    def test_finalizer_shutdowns_use_a_live_capture_child_and_pid_fallback(self):
        fixture = self.prepare()
        before = self.base_entries()
        config = fixture.state / ".supervisor" / "pueue.yml"
        config.parent.mkdir()
        config.write_text("fixture: true\n")
        self.lifetime.private_config = config
        roots = []

        def shutdown(*_args, capture_root, **_options):
            capture_root.assert_live()
            roots.append(capture_root)
            pid_fallback(capture_root)

        def shutdown_pending(_pending, _ledger, *, capture_root, disposal, reader, deadline, closed_roots):
            self.assertIs(reader, self.lifetime.closure_reader)
            self.assertIsNone(deadline)
            shutdown(capture_root=capture_root)

        target = Mock(spec=supervisor.PredecessorShutdownTarget, state=self.root / "predecessor",
                      backup_handle=SimpleNamespace(close=lambda: None))
        pending: SupervisorCleanup = {"delegate": fixture.delegate_binary, "config": config, "client": fixture.provider_bin, "env": {},
                                      "state": fixture.state, "task_ids": []}
        predecessor: PredecessorCleanup = {"client": fixture.provider_bin, "env": {}, "task_ids": [],
                                          "predecessor": target}
        self.lifetime.supervisor_cleanups[:] = [pending, predecessor]
        with patch.object(finalization, "shutdown_pending_private_supervisor",
                          side_effect=shutdown_pending), \
                patch.object(finalization, "shutdown_predecessor_supervisor",
                             side_effect=lambda *_a, capture_root, **_k: (
                                 shutdown(capture_root=capture_root), finalization.PREDECESSOR_SHUT_DOWN)[1]), \
                patch.object(finalization, "shutdown_terminal_private_supervisor", side_effect=shutdown) as primary:
            errors = []
            finalization.shutdown_supplemental_supervisors(errors, self.lifetime)
            finalization.shutdown_primary_supervisor(
                self.arguments(), errors, None, self.lifetime, True, False,
                predecessor_roots=frozenset(), deadline=time.monotonic() + 30,
            )
        self.assertEqual(errors, [])
        self.assertEqual(len(roots), 2)
        primary.assert_not_called()
        self.assertEqual(len({id(root) for root in roots}), 1)
        directory, _ = self.assert_captures_outside_base(before, 4)
        self.assertEqual(roots[0].directory, directory)

    def test_success_root_cleanup_removes_and_consumes_the_capture_child_with_the_base(self):
        # This scenario registers no managed state root, so removal needs no fixture closure records.
        fixture = self.prepare(EXTERNAL_INSPECTION_HANDOFF_SCENARIO)
        initial.dispatch_initial_task(self.arguments(), fixture, self.lifetime, self.responses, self.receipt)
        base = ready_path(self.lifetime.base)
        directory, _ = self.assert_captures_outside_base(self.base_entries(), 6)
        errors = []
        success, cleanup = finalization.finish_root_cleanup(errors, None, self.lifetime, True)
        self.assertEqual(errors, [])
        self.assertTrue(success)
        self.assertEqual(cleanup, {"status": "removed", "verified": True})
        self.assertFalse(base.exists())
        self.assertFalse(directory.exists())
        capture_token = self.lifetime.capture_token
        if capture_token is None:
            self.fail("the fixture must retain its consumed capture token")
        self.assertTrue(capture_token.consumed)


class RecoveryAndHandoffPathTests(CaptureLayoutCase):
    def published_binding_reader(self, state, binding):
        read_json = upgrade_recovery.read_json

        def read(path, *arguments, **options):
            if path == state / ".supervisor/supervisor.identity.json":
                return {"binding": binding}
            return read_json(path, *arguments, **options)

        return read

    def close_recovery_current(self, fixture, delegate, client, config, env, **options):
        self.assertEqual((delegate, client, config, env),
                         (fixture.upgraded_install / "delegate", ready_path(self.lifetime.upgraded_libexec) / "pueue",
                          ready_path(self.lifetime.private_config), self.lifetime.env))
        self.assertEqual(options["state"], fixture.state)
        self.assertEqual(options["task_ids"], tuple(self.lifetime.attempted_task_ids))
        for name, owner in (("capture_root", self.lifetime.capture_token),
                            ("supervisor_cleanups", self.lifetime.supervisor_cleanups),
                            ("disposal", self.lifetime.disposal), ("reader", self.lifetime.closure_reader),
                            ("closed_roots", self.lifetime.closed_roots), ("observe", self.lifetime.primary_observer)):
            self.assertIs(options[name], owner)
        self.assertNotEqual(self.receipt.safe_stage, "supervisor-upgrade-recovery-proved")
        return fake_control(options["capture_root"], {"closed": True})

    def test_recovery_current_close_failure_prevents_proved_stage(self):
        fixture = self.prepare(SUPERVISOR_UPGRADE_RECOVERY_SCENARIO)
        with patch.object(scenario_entry, "run_supervisor_upgrade_recovery") as scenario, \
                patch.object(supervisor, "shutdown_terminal_private_supervisor",
                             side_effect=RuntimeError("current generation closure unresolved")) as close:
            with self.assertRaisesRegex(RuntimeError, "closure unresolved"):
                scenario_entry.run_recovery_scenario("n" * 32, self.lifetime, self.responses, self.receipt, fixture)
            scenario.assert_called_once()
            close.assert_called_once()
        self.assertNotEqual(self.receipt.safe_stage, "supervisor-upgrade-recovery-proved")

    def test_recovery_migrates_after_package_removal_before_capacity_with_captured_response(self):
        fixture = self.prepare(SUPERVISOR_UPGRADE_RECOVERY_SCENARIO)
        before = self.base_entries() - {"old"}
        pair = ready_path(self.lifetime.upgraded_libexec)
        binding = {"client_executable": str(pair / "pueue"), "daemon_executable": str(pair / "pueued"),
                   "executable_identity": "installed-path-v1", "endpoint": "unix:/fixture.sock",
                   "config_path": str(fixture.state / ".supervisor/pueue.yml"), "config_digest": "a" * 64,
                   "resolved_config_sha256": "b" * 64}
        events = []

        def history(**options):
            options["remove_old_package"]()
            events.append("old-package-removed")
            return binding, {}, self.root, STUB_HISTORY

        run_json = upgrade_recovery.run_json

        def migrate(*arguments, **options):
            self.assertEqual(events, ["old-package-removed"])
            self.assertFalse(ready_path(self.lifetime.old_libexec).exists())
            events.append("public-migrate")
            return run_json(*arguments, **options)

        def capacity(**_options):
            receipt = self.responses / "upgrade-supervisor-migrate.json"
            self.assertTrue(receipt.is_file(), "recovered capacity started without public migration")
            captured = json.loads(receipt.read_text())
            self.assertEqual(captured["exit_code"], 0)
            self.assertEqual(captured["response"]["supervisor_control"],
                             {"state": "migrated", "next_action": "retry_dispatch"})
            self.assertFalse(ready_path(self.lifetime.old_libexec).exists())
            events.append("capacity")

        def close(*arguments, **options):
            self.assertEqual(events[-1], "pending-package")
            result = self.close_recovery_current(fixture, *arguments, **options)
            events.append("terminal-close")
            return result

        with patch.object(upgrade_recovery, "_upgrade_task_operations", return_value=(None, Mock())), \
                patch.object(upgrade_recovery, "prepare_upgrade_history", side_effect=history), \
                patch.object(upgrade_recovery, "_prove_recovered_capacity", side_effect=capacity) as prove, \
                patch.object(upgrade_history, "snapshot", return_value=STUB_HISTORY), \
                patch.object(upgrade_recovery, "read_json", side_effect=self.published_binding_reader(fixture.state, binding)), \
                patch.object(upgrade_recovery, "assert_state_supervisor_pair", return_value=pair), \
                patch.object(upgrade_recovery, "run_pending_package_upgrade", side_effect=lambda **_k: events.append("pending-package")), \
                patch.object(upgrade_recovery, "run_json", side_effect=migrate) as command, \
                patch.object(supervisor, "shutdown_terminal_private_supervisor", side_effect=close) as closed:
            scenario_entry.run_recovery_scenario("n" * 32, self.lifetime, self.responses, self.receipt, fixture)
        self.assertEqual(events, ["old-package-removed", "public-migrate", "capacity", "pending-package", "terminal-close"])
        closed.assert_called_once()
        prove.assert_called_once()
        command.assert_called_once()
        self.assertEqual(command.call_args.args[:2], (fixture.upgraded_install / "delegate", self.lifetime.env))
        self.assertEqual(command.call_args.args[2], ["--root", str(fixture.state), "supervisor", "migrate", "--json"])
        self.assertEqual(command.call_args.kwargs["timeout"], 120)
        self.assertTrue(command.call_args.kwargs["capture_response"])
        self.assertEqual(command.call_args.kwargs["capture_root"], self.lifetime.capture_token)
        self.assert_captures_outside_base(before, 4)

    def test_recovery_rejected_migration_never_dispatches_capacity_or_stages_later_package(self):
        fixture = self.prepare(SUPERVISOR_UPGRADE_RECOVERY_SCENARIO)
        pair = ready_path(self.lifetime.upgraded_libexec)
        binding = {"client_executable": str(pair / "pueue"), "daemon_executable": str(pair / "pueued"),
                   "executable_identity": "installed-path-v1", "endpoint": "unix:/fixture.sock",
                   "config_path": str(fixture.state / ".supervisor/pueue.yml"), "config_digest": "a" * 64,
                   "resolved_config_sha256": "b" * 64}
        valid = 'response = {"supervisor_control": {"state": "migrated", "next_action": "retry_dispatch"}}'
        cases = (
            ("malformed", {"supervisor_control": []}, 0),
            ("blocked", {"supervisor_control": {"state": "blocked", "next_action": "wait_for_legacy_work"}}, 0),
            ("wrong action", {"supervisor_control": {"state": "migrated", "next_action": "stop_and_report"}}, 0),
            ("refused", {"supervisor_control": {"state": "unavailable", "next_action": "stop_and_report"}}, 1),
        )
        for name, response, exit_code in cases:
            source = FAKE_DELEGATE.format(python=sys.executable, slow=SLOW_TASK)
            self.assertEqual(source.count(valid), 1)
            source = source.replace(valid, "response = " + repr(response)) + "\nsys.exit(%d)\n" % exit_code
            (fixture.upgraded_install / "delegate").write_text(source)
            expected_error = "delegate command failed" if exit_code else "upgrade migration did not authorize recovered capacity"
            collect = Mock()
            with self.subTest(response=name), \
                    patch.object(upgrade_recovery, "_upgrade_task_operations", return_value=(None, collect)), \
                    patch.object(upgrade_recovery, "prepare_upgrade_history", return_value=(binding, {}, self.root, STUB_HISTORY)), \
                    patch.object(upgrade_recovery, "_prove_recovered_capacity") as capacity, \
                    patch.object(upgrade_history, "snapshot", return_value=STUB_HISTORY), \
                    patch.object(upgrade_recovery, "read_json", side_effect=self.published_binding_reader(fixture.state, binding)), \
                    patch.object(upgrade_recovery, "assert_state_supervisor_pair", return_value=pair), \
                    patch.object(upgrade_recovery, "run_pending_package_upgrade") as pending, \
                    patch.object(supervisor, "shutdown_terminal_private_supervisor") as close:
                with self.assertRaisesRegex(RuntimeError, expected_error):
                    scenario_entry.run_recovery_scenario("n" * 32, self.lifetime, self.responses, self.receipt, fixture)
                capacity.assert_not_called()
                pending.assert_not_called()
                close.assert_not_called()
                collect.assert_not_called()
                captured = json.loads((self.responses / "upgrade-supervisor-migrate.json").read_text())
                self.assertEqual(captured["exit_code"], exit_code)

    def test_recovery_pending_package_uses_fixture_base_and_owned_capture_child(self):
        fixture = self.prepare(SUPERVISOR_UPGRADE_RECOVERY_SCENARIO)
        base = ready_path(self.lifetime.base)
        before = self.base_entries()
        pair = ready_path(self.lifetime.upgraded_libexec)
        binding = {"client_executable": str(pair / "pueue"), "daemon_executable": str(pair / "pueued"),
                   "executable_identity": "installed-path-v1", "endpoint": "unix:/fixture.sock",
                   "config_path": str(fixture.state / ".supervisor/pueue.yml"), "config_digest": "a" * 64,
                   "resolved_config_sha256": "b" * 64}
        staged = {}
        cleanup = {"predecessor": object()}

        initial = fixture.state / ".supervisor/supervisor.identity.json"
        initial.parent.mkdir(parents=True, exist_ok=True)
        for name in ("transition.lock", "bootstrap.lock"):
            (initial.parent / name).touch(mode=0o600)
        initial.write_bytes(canonical_go_json({"schema_version": 1, "binding": binding}))

        def stage(*, base, source_root, **_options):
            staged.update(base=base, source_root=source_root)
            root_id = "a" * 32
            source = {"schema_version": 1, "root_id": root_id, "supervisor": binding,
                      "name": "delegation-inspection-" + root_id, "parallel_tasks": 1}
            target = {**binding, "client_executable": str(base / "pending-package/libexec/pueue"),
                      "daemon_executable": str(base / "pending-package/libexec/pueued"),
                      "config_digest": "c" * 64, "resolved_config_sha256": "d" * 64,
                      "endpoint": "unix:" + str(initial.parent / "run/upgrade.sock")}
            successor = {**source, "supervisor": target}
            request = fixture.state / "inspection-group/request.json"
            request.parent.mkdir(parents=True, exist_ok=True)
            request.write_bytes(canonical_go_json(source))
            private = fixture.state / ".supervisor/migration.json"
            private.parent.mkdir(parents=True, exist_ok=True)
            private.write_text(json.dumps({"legacy": binding}))
            group = {"schema_version": 1, "root_id": root_id,
                     "legacy_sha256": hashlib.sha256(canonical_go_json(source)).hexdigest(),
                     "successor_sha256": hashlib.sha256(canonical_go_json(successor)).hexdigest(),
                     "successor": successor}
            (request.parent / "migration.json").write_bytes(canonical_go_json(group))
            staged["current"] = {**target, "client_executable": binding["client_executable"],
                                 "daemon_executable": binding["daemon_executable"]}
            return base / "pending-package/libexec", binding, base / "upgrade-legacy-control.yml", "", cleanup

        def collect(*_args):
            return None

        def control(_delegate, _environment, _arguments, *, capture_root, receipt, **_options):
            if receipt == self.responses / "upgrade-supervisor-migrate.json":
                response = {"supervisor_control": {"state": "migrated", "next_action": "retry_dispatch"}}
            else:
                self.assertEqual(receipt, self.responses / "upgrade-reversible-retarget.json")
                directory = fixture.state / "inspection-group"
                primary = json.loads((directory / "migration.json").read_text())
                request = json.loads((directory / "request.json").read_text())
                successor = {**request, "supervisor": staged["current"]}
                completion = {"schema_version": 1, "root_id": request["root_id"],
                              "legacy_sha256": primary["legacy_sha256"],
                              "successor_sha256": hashlib.sha256(canonical_go_json(successor)).hexdigest(),
                              "successor": successor}
                initial.write_bytes(canonical_go_json({"schema_version": 1, "binding": staged["current"]}))
                (initial.parent / "daemon.identity.json").write_bytes(canonical_go_json({"executable_identity": "installed-path-v1",
                    "executable": binding["daemon_executable"]}))
                (initial.parent / "migration.json").unlink()
                for name in ("migration-complete.json", "migration-" + completion["successor_sha256"][:32] + ".json"):
                    (directory / name).write_bytes(canonical_go_json(completion))
                response = {"supervisor_control": {"state": "migrated", "next_action": "retry_dispatch"}}
            return fake_control(capture_root, response)

        with patch.object(upgrade_recovery, "_upgrade_task_operations", return_value=(None, collect)), \
                patch.object(upgrade_recovery, "prepare_upgrade_history",
                             return_value=(binding, {}, self.root, STUB_HISTORY)), \
                patch.object(upgrade_recovery, "_prove_recovered_capacity"), \
                patch.object(upgrade_history, "snapshot", return_value=STUB_HISTORY), \
                patch.object(upgrade_recovery, "assert_state_supervisor_pair", return_value=pair), \
                patch.object(upgrade_pending, "stage_pending_package", side_effect=stage), \
                patch.object(upgrade_pending, "interrupt_pending_migration",
                             side_effect=lambda *, capture_root, **_k: (
                                 fake_control(capture_root, {"blocked": True}), "/fixture.sock")[1]), \
                patch.object(upgrade_recovery, "run_json", side_effect=control), \
                patch.object(upgrade_pending, "run_json", side_effect=control), \
                patch.object(upgrade_pending, "await_pending_predecessor",
                             side_effect=lambda capture_root, _target: pid_fallback(capture_root)), \
                patch.object(upgrade_pending, "release_pending_predecessor"), \
                patch.object(upgrade_pending, "pueue_snapshot", side_effect=lambda *_a, capture_root, **_k:
                             fake_control(capture_root, {"tasks": {"7": {"id": 7, "label": "original ended row"}}})), \
                patch.object(supervisor, "shutdown_terminal_private_supervisor",
                             side_effect=lambda *a, **k: self.close_recovery_current(fixture, *a, **k)) as close:
            scenario_entry.run_recovery_scenario("n" * 32, self.lifetime, self.responses, self.receipt, fixture)
        self.assertEqual(staged["base"], base)
        self.assertEqual(staged["source_root"], fixture.source_root)
        close.assert_called_once()
        directory, _ = self.assert_captures_outside_base(before, 14)
        self.assertNotEqual(directory, staged["base"])

    def test_handoff_reads_the_base_client_call_log_and_captures_outside_base(self):
        fixture = self.prepare(EXTERNAL_INSPECTION_HANDOFF_SCENARIO)
        base = ready_path(self.lifetime.base)
        call_log = base / "old-client-starts-calls"
        read = []

        def run_case(case):
            task_commands, _control, evidence, _record = handoff._initialize_handoff_case(
                case, handoff.HandoffCleanup()
            )
            # The real installed old client wrapper logs a genuine external status observation.
            argv = ["--config", str(task_commands.external_config), "status", "--json"]
            observed = run_captured_command(
                [str(case.client), *argv],
                {"PATH": "/usr/bin:/bin", "DELEGATE_ACCEPTANCE_PHASE": EXTERNAL_OBSERVATION_PHASE},
                10,
                capture_root=case.capture_root,
            )
            self.assertEqual(observed.returncode, 0)
            logged = wrapper_call_records(call_log, "client", "old")
            self.assertEqual(logged[-1]["phase"], EXTERNAL_OBSERVATION_PHASE)
            self.assertEqual(logged[-1]["command"], "status")
            self.assertEqual(logged[-1]["arguments_sha256"],
                             hashlib.sha256(" ".join(argv).encode()).hexdigest())
            read.append((task_commands.external_client_calls(), logged[-1:], len(logged)))
            return evidence

        before = self.base_entries()
        with patch.object(handoff, "_run_handoff_case", side_effect=run_case):
            scenario_entry.run_handoff_scenarios("n" * 32, self.lifetime, self.responses, self.receipt, fixture)
        self.assertEqual(len(read), len(scenario_entry.HANDOFF_CASES))
        for index, (calls, expected, logged_count) in enumerate(read):
            self.assertEqual(calls, expected)
            self.assertEqual(logged_count, index + 1)
        designed = frozenset({
            call_log.name, "old-client-starts", "old-client-starts-arguments",
            "external-supervisor", "external-supervisor-processes",
            "external-handoff-waiting-brief.md",
            *("external-handoff-" + label for label, _action in scenario_entry.HANDOFF_CASES[1:]),
        })
        self.assert_captures_outside_base(before, 2 * len(scenario_entry.HANDOFF_CASES), designed)


class EarlyCaptureChildFailureTests(CaptureLayoutCase):
    def test_capture_child_collision_refuses_before_supervisor_setup_and_retains_the_base(self):
        outside = self.root / "outside"
        outside.mkdir()
        created = []
        real_mkdtemp = tempfile.mkdtemp

        def colliding_mkdtemp(*args, **options):
            path = real_mkdtemp(*args, **options)
            created.append(Path(path))
            (Path(path) / "private-control-captures").symlink_to(outside)
            return path

        with patch.object(fixture_setup.tempfile, "mkdtemp", side_effect=colliding_mkdtemp):
            with self.assertRaises(FileExistsError) as raised:
                self.prepare()
        base = created[0].resolve()
        self.assertIn("private-control-captures", str(raised.exception))
        self.assertEqual(ready_path(self.lifetime.base), base)
        self.assertIsNone(self.lifetime.capture_token)
        self.assertIsNone(self.lifetime.private_config)
        self.assertEqual(self.lifetime.supervisor_cleanups, [])
        self.assertEqual(self.lifetime.managed_state_roots, [])
        self.assertEqual(sorted(path.name for path in base.iterdir()), ["private-control-captures"])
        with patch.object(finalization, "shutdown_terminal_private_supervisor") as shutdown:
            finalization.finalize_fixture(
                self.arguments(), RuntimeError("setup"), self.lifetime, self.receipt, False
            )
        shutdown.assert_not_called()
        self.assertTrue(base.is_dir())
        self.assertEqual(os.readlink(base / "private-control-captures"), str(outside))
        self.assertEqual(list(outside.iterdir()), [])
        written = json.loads((self.root / "receipt.json").read_text())
        self.assertEqual(written["cleanup"]["private_root"], {"status": "retained", "verified": True})


if __name__ == "__main__":
    unittest.main()
