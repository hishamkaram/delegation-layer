"""Verify daemon shutdown, driver finalization and failure reporting."""

import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch
from types import SimpleNamespace
import scripts.acceptance.provider_drivers.agy.cli as gate

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.directories import operations as directories_operations
from scripts.acceptance.provider_drivers.agy import receipts as agy_receipts
from scripts.acceptance.provider_drivers.agy import prepared as agy_prepared
from scripts.acceptance.provider_drivers.agy import runner as agy_runner
from scripts.acceptance.provider_drivers.agy import shutdown as agy_shutdown
from scripts.acceptance.provider_drivers.agy.tests.book import ObservedDaemon
from scripts.acceptance.provider_drivers.agy.tests.book import ProcessBookFixture


class NativeHarnessTests(ProcessBookFixture):
    def test_daemon_exit_does_not_prove_queue_cleanup(self):
        with tempfile.TemporaryDirectory(prefix='agy-exited-supervisor-') as directory:
            run = gate.NativeRun.__new__(gate.NativeRun)
            run.output = Path(directory)
            run.processes = SimpleNamespace(entries=[], pending=lambda **kwargs: [])
            run.daemon = ObservedDaemon(pid=123, result={
                'exit_code': -15, 'natural_wait': False,
            })
            run.dispatch_attempts = {'a' * 32}
            run.final_queue = None
            self.assertFalse(run.failure_shutdown())
            marker = json.loads((run.output / 'supervisor-exited-by-signal.json').read_text())
            self.assertFalse(marker['cleanup_complete'])
            self.assertFalse(marker['natural_wait'])

    def test_failure_shutdown_stops_at_finite_observation_deadline(self):
        with tempfile.TemporaryDirectory(prefix='agy-cleanup-deadline-') as directory:
            run = gate.NativeRun.__new__(gate.NativeRun)
            run.output = Path(directory)
            run.processes = SimpleNamespace(
                entries=[], pending=lambda **_kwargs: [{'pid': 17}])
            run.daemon = ObservedDaemon(result=None)
            run.dispatch_attempts = {'a' * 32}
            run.final_queue = None
            with patch.object(agy_shutdown, 'failure_cleanup_deadline', return_value=10.0), \
                    patch.object(agy_shutdown, 'wait_for_failure_cleanup', return_value=False):
                self.assertFalse(run.failure_shutdown())
            receipt = json.loads((run.output / 'retention-error.json').read_text())
            self.assertEqual(receipt['error'],
                             'owned acceptance processes did not finish naturally')
            self.assertEqual(receipt['signals_sent'], 0)

    def test_lost_dispatch_response_is_not_empty_queue(self):
        run = gate.NativeRun.__new__(gate.NativeRun)
        task = 'a' * 32
        run.dispatch_attempts = {task}
        run.root_id = 'b' * 32
        run.runner = Path('/controlled/delegate-run')
        run.prepared = agy_prepared.Prepared.__new__(agy_prepared.Prepared)
        run.prepared.state = Path('/controlled/state')
        command = f'{run.runner} --guardian --supervised --root {run.prepared.state} {task}'
        row = {'label': 'delegate:' + 'b' * 32 + ':' + task,
               'command': command, 'original_command': command, 'path': '/controlled',
               'group': 'default',
               'id': 0,
               'status': {'Running': {}}}
        self.assertFalse(run.failure_queue_finished({'tasks': {}}))
        self.assertFalse(run.failure_queue_finished({'tasks': {'0': row}}))
        row['status'] = {'Done': {'result': 'Success'}}
        with patch.object(agy_runner, 'validate_managed_lifetime_closure',
                          side_effect=gate.AcceptanceFailure('lifetime is incomplete')):
            self.assertFalse(run.failure_queue_finished({'tasks': {'0': row}}))
        with patch.object(agy_runner, 'validate_managed_lifetime_closure',
                          return_value={'root_id': 'b' * 32, 'tasks': {}, 'inspections': {}}):
            self.assertTrue(run.failure_queue_finished({'tasks': {'0': row}}))
        run.root_id = 'c' * 32
        self.assertFalse(run.failure_queue_finished({'tasks': {'0': row}}))
        run.root_id = 'b' * 32
        self.assertFalse(run.failure_queue_finished({'tasks': {'0': row, '1': row}}))
        run.dispatch_attempts = set()
        self.assertFalse(run.failure_queue_finished({'tasks': {'0': row}}))
        self.assertTrue(run.failure_queue_finished({'tasks': {}}))

    def test_finalize_removes_only_fresh_prepared_roots(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            state_parent = root / "states"
            workspace_parent = root / "workspaces"
            pueue_parent = root / "pueue"
            output = root / "evidence"
            state = state_parent / "agy-run" / "state"
            scratch = workspace_parent / "agy-run"
            pueue = pueue_parent / "agy-pueue"
            output.mkdir()
            pueue_parent.mkdir()
            owner = directories_operations.DirectoryOwner()
            state_parent_token = owner.create(
                "state parent", state_parent, root)
            state_run_token = owner.create(
                "state run", state.parent, state_parent)
            state_token = owner.create("state", state, state.parent)
            workspace_parent_token = owner.create(
                "workspace parent", workspace_parent, root)
            scratch_token = owner.create("workspace", scratch, workspace_parent)
            raw_token = owner.create("raw process captures", output / "processes", output)
            pueue_token = owner.create("private pueue", pueue, pueue_parent)
            run = object.__new__(gate.NativeRun)
            run.output = output
            run.daemon_done = True
            run.processes = SimpleNamespace(capture_root=raw_token)
            run.prepared = agy_prepared.Prepared.__new__(agy_prepared.Prepared)
            run.prepared.state = state
            run.prepared.scratch = scratch
            run.prepared.owned_directories = (
                    state_parent_token, state_run_token, state_token,
                    workspace_parent_token, scratch_token,
                )
            run.dispatch_attempts = set()
            run.pueue_base = pueue
            run.pueue_owned_directories = (pueue_token,)
            with patch.object(agy_prepared, "DEFAULT_STATE_PARENT", state_parent), \
                    patch.object(agy_prepared, "DEFAULT_WORKSPACE_PARENT", workspace_parent), \
                    patch.object(agy_runner, "PUEUE_PARENT", pueue_parent), \
                    patch.object(agy_runner, "validate_managed_lifetime_closure",
                                 return_value={"root_id": "a" * 32, "tasks": {}, "inspections": {}}):
                self.assertTrue(run.finalize(True))

            self.assertFalse(state.parent.exists())
            self.assertFalse(scratch.exists())
            self.assertTrue(pueue_parent.is_dir())
            self.assertFalse(pueue.exists())
            self.assertFalse((output / "processes").exists())

    def test_diagnostic_failure_does_not_skip_failure_cleanup(self):
        calls = []
        run = gate.NativeRun.__new__(gate.NativeRun)
        self.enterContext(patch.object(run, 'failure_shutdown', side_effect=lambda: calls.append("shutdown") or True))
        self.enterContext(patch.object(run, 'finalize', side_effect=lambda success: calls.append(("finalize", success)) or True))
        with patch.object(agy_receipts, 'failure_receipt', side_effect=OSError('diagnostic disk full')):
            result = gate.handle_failure(None, RuntimeError('primary failure'), run, False)

        self.assertEqual(result, 1)
        self.assertEqual(calls, ["shutdown", ("finalize", False)])

    def test_cleanup_failure_is_fatal_even_for_blocked_failure(self):
        run = gate.NativeRun.__new__(gate.NativeRun)
        self.enterContext(patch.object(run, 'failure_shutdown', return_value=False))
        self.enterContext(patch.object(run, 'finalize', return_value=True))
        with patch.object(agy_receipts, 'failure_receipt'):
            result = gate.handle_failure(None, gate.BlockedFailure('missing provider'), run, True)

        self.assertEqual(result, 1)

    def test_behavioral_success_is_not_published_when_finalization_fails(self):
        for failure in (False, OSError("injected finalization failure")):
            with self.subTest(failure=repr(failure)), \
                    tempfile.TemporaryDirectory(prefix="agy-finalize-unit-") as temporary:
                output = Path(temporary) / "evidence"
                prepared = agy_prepared.Prepared.__new__(agy_prepared.Prepared)
                prepared.state = Path(temporary) / "state"
                calls = []

                def finalize(success):
                    calls.append(success)
                    if success and isinstance(failure, BaseException):
                        raise failure
                    return not success or failure is not False

                run = SimpleNamespace(
                    prepared=prepared,
                    pueue_base=None,
                    processed_turns=[],
                    processes=SimpleNamespace(pending=lambda: []),
                    daemon=None,
                    run=lambda: {"gate": "acceptance-agy", "status": "passed"},
                    finalize=finalize,
                    failure_shutdown=lambda: True,
                )
                with patch.object(gate, "fresh_prepared", return_value=prepared), \
                        patch.object(gate, "choose_output", return_value=output), \
                        patch.object(gate, "NativeRun", return_value=run):
                    code = gate.main([])

                self.assertEqual(code, 1)
                self.assertEqual(calls, [True, False])
                self.assertFalse((output / "success.json").exists())
                self.assertTrue((output / "failure.json").is_file())
                cleanup = json.loads((output / "failure-cleanup.json").read_text())
                self.assertTrue(cleanup["passed_receipt_absent"])
                self.assertTrue(cleanup["artifact_finalization_completed"])

    def test_fresh_and_setup_failures_always_publish_terminal_receipts(self):
        for stage, prepared_failure in (
                ('fresh-prepared', True), ('setup', False)):
            with self.subTest(stage=stage), tempfile.TemporaryDirectory(
                    prefix='agy-terminal-receipt-') as temporary:
                root = Path(temporary)
                output = root / 'evidence'
                removed_resource = None
                expected_retained = set()
                if prepared_failure:
                    fresh = patch.object(
                        gate, 'fresh_prepared', side_effect=OSError('injected preparation failure'))
                    native = patch.object(gate, 'NativeRun')
                else:
                    ownership = directories_operations.DirectoryOwner()
                    state_token = ownership.create(
                        'prepared state', root / 'prepared-state', root)
                    workspace = root / 'retained-workspace'
                    scratch = root / 'retained-scratch'
                    workspace.mkdir()
                    scratch.mkdir()
                    prepared = agy_prepared.Prepared.__new__(agy_prepared.Prepared)
                    prepared.state = state_token.directory
                    prepared.workspace = workspace
                    prepared.scratch = scratch
                    prepared.owned_directories = ownership.transfer()
                    removed_resource = state_token.directory
                    expected_retained = {str(workspace), str(scratch)}
                    fresh = patch.object(gate, 'fresh_prepared', return_value=prepared)
                    native = patch.object(
                        gate.NativeRun, '__init__', side_effect=OSError('injected setup failure'))
                with fresh, native, patch.object(gate, 'reject_tmp'):
                    code = gate.main(['--output', str(output)])
                self.assertEqual(code, 1)
                receipt = json.loads((output / 'failure.json').read_text())
                self.assertEqual(receipt['stage'], stage)
                self.assertIn('lifetime_closure', receipt)
                self.assertIn('cleanup', receipt)
                self.assertIn('retained_resources', receipt)
                self.assertIn('unresolved_facts', receipt)
                self.assertEqual(receipt['cleanup']['status'], 'completed')
                if stage == 'setup':
                    self.assertIsNotNone(removed_resource)
                    assert isinstance(removed_resource, Path)
                    self.assertFalse(removed_resource.exists())
                    retained = set(receipt['retained_resources'])
                    self.assertNotIn(str(removed_resource), retained)
                    self.assertTrue(expected_retained <= retained)
                    self.assertTrue(all(
                        Path(item).exists() or Path(item).is_symlink()
                        for item in retained))
                    self.assertNotIn(
                        'acceptance cleanup has not completed', receipt['unresolved_facts'])
                    self.assertNotIn('acceptance cleanup failed', receipt['unresolved_facts'])
                    self.assertIn(
                        'acceptance run was not constructed', receipt['unresolved_facts'])


if __name__ == '__main__':
    unittest.main()
