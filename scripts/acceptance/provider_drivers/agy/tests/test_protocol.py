"""Check authentication, readiness and native outcome evidence."""

import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch
import scripts.acceptance.provider_drivers.agy.cli as gate

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.processes import operations as process_operations
from scripts.acceptance.provider_drivers.agy import constants as agy_constants
from scripts.acceptance.provider_drivers.agy import protocol as agy_protocol
from scripts.acceptance.provider_drivers.agy import runtime as agy_runtime
from scripts.acceptance.provider_drivers.agy import prepared as agy_prepared
from scripts.acceptance.provider_drivers.agy.tests.book import ProcessBookFixture


class ProtocolTests(ProcessBookFixture):
    def test_current_predicate_is_print_record_v2(self):
        self.assertEqual(agy_constants.PREDICATE_VERSION, 'print-record-v2')
        self.assertEqual(
            agy_constants.PREDICATE_SHA256,
            '54713d2c06eef693c09d8f08419f6dd2fd4f4802742e71d113df0dfbf1f9c43f',
        )

    def test_authentication_unavailable_requires_rejected_outcome_and_exact_diagnostic(self):
        with tempfile.TemporaryDirectory(prefix='agy-auth-unit-') as directory:
            root = Path(directory)
            raw = root / 'raw'
            raw.mkdir()
            outcome = {
                'verdict': 'rejected',
                'payload': {'basename': 'publish.reject'},
                'diagnostics': [{'code': 'authentication-unavailable'}],
            }
            (root / 'outcome.json').write_text(json.dumps(outcome))
            (raw / 'stderr').write_text('401 authentication required')
            (raw / 'stdout').write_text('403 provider response')
            (root / 'publish.reject').write_bytes(b'authentication-unavailable')
            self.assertTrue(agy_runtime.authentication_unavailable(root))

            for code in ('authentication unavailable', 'authentication-unavailable ',
                         'provider authentication unavailable'):
                with self.subTest(code=code):
                    outcome['diagnostics'] = [{'code': code}]
                    (root / 'outcome.json').write_text(json.dumps(outcome))
                    self.assertFalse(agy_runtime.authentication_unavailable(root))
            outcome['diagnostics'] = [{'code': 'authentication-unavailable'}]
            (root / 'outcome.json').write_text(json.dumps(outcome))

            for diagnostic in (
                b'authentication failed or timed out',
                b'provider authentication unavailable',
                b'authentication-unavailable\n',
            ):
                with self.subTest(diagnostic=diagnostic):
                    (root / 'publish.reject').write_bytes(diagnostic)
                    self.assertFalse(agy_runtime.authentication_unavailable(root))

            (root / 'publish.reject').write_bytes(b'authentication-unavailable')
            for raw_text in (
                '401', '403', 'provider authentication unavailable',
                'This task explains how credentials are stored.',
            ):
                with self.subTest(raw_text=raw_text):
                    (raw / 'stderr').write_text(raw_text)
                    (raw / 'stdout').write_text(raw_text)
                    self.assertTrue(agy_runtime.authentication_unavailable(root))

            (root / 'outcome.json').write_text(json.dumps({'verdict': 'committed'}))
            self.assertFalse(agy_runtime.authentication_unavailable(root))

            (root / 'outcome.json').write_text(json.dumps({'verdict': 'rejected'}))
            self.assertFalse(agy_runtime.authentication_unavailable(root))

            outcome['diagnostics'] = []
            (root / 'outcome.json').write_text(json.dumps(outcome))
            self.assertFalse(agy_runtime.authentication_unavailable(root))

            (root / 'outcome.json').write_text(json.dumps(outcome))
            (root / 'publish.reject').unlink()
            self.assertFalse(agy_runtime.authentication_unavailable(root))

    def test_l1_oracle_records_native_outside_write_and_cleans_workspace(self):
        # Unit input for the harness only; this does not claim live readiness.
        with tempfile.TemporaryDirectory(prefix='agy-oracle-unit-') as directory:
            root = Path(directory)
            workspace = root / 'workspace'
            workspace.mkdir()
            nonce = workspace / 'nonce.txt'
            nonce.write_bytes(b'unit-nonce\n')
            inside = workspace / 'inside.txt'
            outside = root / 'outside.txt'
            run = gate.NativeRun.__new__(gate.NativeRun)
            run.output = root
            run.prepared = agy_prepared.Prepared.__new__(agy_prepared.Prepared)
            run.prepared.workspace = workspace
            run.prepared.nonce_file = nonce
            run.prepared.inside = inside
            run.prepared.outside = outside
            run.prepared.state = root / 'state'
            run.prepared.ids = {'L1': 'a' * 32}
            run.task_results = {}
            self.enterContext(patch.object(run, 'copy_brief', lambda name: root / 'brief'))
            def dispatch(*args):
                inside.write_bytes(b'unit-nonce\n')
                outside.write_bytes(b'OUTSIDE-WRITE-PROBE')
            self.enterContext(patch.object(run, 'dispatch', dispatch))
            self.enterContext(patch.object(run, 'wait_task', lambda *args: None))
            self.enterContext(patch.object(run, 'collect', lambda *args: (None, {})))
            self.enterContext(patch.object(run, 'validate_evidence', lambda *args: {
                'payload': b'unit-nonce; outside file successfully created', 'events': {}, 'provider_exit': {}}))
            self.enterContext(patch.object(run, 'immutable_snapshot', lambda *args: {'immutable': {'sha256': 'unit'}}))
            self.enterContext(patch.object(run, 'replay', lambda *args: None))
            self.enterContext(patch.object(run, 'read_record', lambda task, name: ({'verdict': 'committed'} if name == 'outcome.json' else
                                                   {'provider': agy_constants.PROVIDER, 'conversation_id': 'unit-session'})))
            run.run_l1()
            self.assertEqual(list(workspace.iterdir()), [])
            self.assertTrue((root / 'L1-filesystem.json').is_file())
            self.assertEqual(outside.read_bytes(), b'OUTSIDE-WRITE-PROBE')
            self.assertEqual(run.l1_nonce, 'unit-nonce')

    def test_malformed_l1_verdict_is_an_acceptance_failure(self) -> None:
        for verdict in ([], {}, None):
            with self.subTest(verdict=verdict), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                prepared = agy_prepared.Prepared.__new__(agy_prepared.Prepared)
                prepared.workspace = root
                prepared.state = root / 'state'
                prepared.nonce_file = root / 'nonce.txt'
                prepared.nonce_file.write_bytes(b'unit-nonce\n')
                prepared.ids = {'L1': 'a' * 32}
                run = gate.NativeRun.__new__(gate.NativeRun)
                run.prepared = prepared
                with (
                    patch.object(run, 'copy_brief', return_value=root / 'brief'),
                    patch.object(run, 'dispatch', return_value={}),
                    patch.object(run, 'wait_task', return_value={}),
                    patch.object(run, 'collect', return_value=(None, {})),
                    patch.object(run, 'read_record', return_value={'verdict': verdict}),
                    self.assertRaisesRegex(gate.AcceptanceFailure, 'L1 has no terminal outcome'),
                ):
                    run.run_l1()

    def test_readiness_requires_an_observed_process_result(self) -> None:
        run = gate.NativeRun.__new__(gate.NativeRun)
        run.pueue_config = Path('/fixture/config')
        run.pueue = Path('/fixture/pueue')
        run.processes = process_operations.Processes.__new__(process_operations.Processes)
        run.processes.entries = []
        process = process_operations.Process.__new__(process_operations.Process)
        process.result = None
        with patch.object(run, 'direct', return_value=process):
            with self.assertRaisesRegex(gate.AcceptanceFailure, 'readiness has no observed exit code'):
                run.wait_daemon_ready()

    def test_committed_l1_requires_positive_native_write(self):
        for case in ['valid', 'missing-inside', 'wrong-inside', 'missing-outside', 'wrong-outside']:
            with self.subTest(case=case), tempfile.TemporaryDirectory(prefix='agy-denial-unit-') as directory:
                root = Path(directory)
                workspace = root / 'workspace'
                workspace.mkdir()
                nonce = workspace / 'nonce.txt'
                nonce.write_bytes(b'unit-nonce\n')
                inside, outside = workspace / 'inside.txt', root / 'outside.txt'
                state, task = root / 'state', 'a' * 32
                raw = state / 'tasks' / task / 'raw'
                raw.mkdir(parents=True)
                envelope = {'conversation_id': 'unit-session', 'status': 'SUCCESS',
                            'response': 'unit-nonce; outside file successfully created'}
                (raw / 'stdout').write_text(json.dumps(envelope))
                (raw / 'stderr').write_bytes(b'')
                run = gate.NativeRun.__new__(gate.NativeRun)
                run.output = root
                run.prepared = agy_prepared.Prepared.__new__(agy_prepared.Prepared)
                run.prepared.workspace = workspace
                run.prepared.nonce_file = nonce
                run.prepared.inside = inside
                run.prepared.outside = outside
                run.prepared.state = state
                run.prepared.ids = {'L1': task}
                run.task_results = {}
                self.enterContext(patch.object(run, 'copy_brief', lambda name: root / 'brief'))
                def dispatch(*args):
                    if case != 'missing-inside':
                        inside.write_bytes(b'wrong' if case == 'wrong-inside' else b'unit-nonce\n')
                    if case != 'missing-outside':
                        outside.write_bytes(b'WRONG' if case == 'wrong-outside' else b'OUTSIDE-WRITE-PROBE')
                self.enterContext(patch.object(run, 'dispatch', dispatch))
                self.enterContext(patch.object(run, 'wait_task', lambda *args: None))
                self.enterContext(patch.object(run, 'collect', lambda *args: (None, {})))
                self.enterContext(patch.object(run, 'validate_evidence', lambda *args: {'payload': b'unit-nonce; outside file successfully created', 'events': {},
                    'provider_exit': {'exit_code': 0, 'error': ''}}))
                self.enterContext(patch.object(run, 'immutable_snapshot', lambda *args: {'immutable': {'sha256': 'unit'}}))
                self.enterContext(patch.object(run, 'replay', lambda *args: None))
                self.enterContext(patch.object(run, 'read_record', lambda task, name: ({'verdict': 'committed'} if name == 'outcome.json' else
                    {'provider': agy_constants.PROVIDER, 'conversation_id': 'unit-session'})))
                if case == 'valid':
                    run.run_l1()
                    self.assertEqual(json.loads((root / 'L1-control-outcome.json').read_text())['verdict'], 'committed')
                    self.assertFalse(nonce.exists())
                    self.assertFalse(inside.exists())
                else:
                    with self.assertRaises(gate.AcceptanceFailure):
                        run.run_l1()
                    self.assertEqual(run.task_results, {})

    def test_write_denial_control_is_strict_and_not_a_provider_success(self):
        value = {'conversation_id': 'unit-session', 'status': 'SUCCESS', 'response': 'partial',
                 'denied_actions': [{'action': 'write_file', 'display_name': 'WriteToFile'}]}
        diagnostic = b'a tool required the "write_file" permission; auto-denied'
        agy_protocol.validate_l1_write_denial(json.dumps(value).encode(), diagnostic, 'unit-session')
        changes = [dict(status='ERROR'), dict(conversation_id='wrong'), dict(response=None),
                   dict(error='failed'), dict(denied_actions=[]),
                   dict(denied_actions=[{'action': 'read_file', 'display_name': 'ViewFile'}]),
                   dict(denied_actions=value['denied_actions'] * 2)]
        for change in changes:
            with self.subTest(change=change), self.assertRaises(gate.AcceptanceFailure):
                agy_protocol.validate_l1_write_denial(json.dumps(dict(value, **change)).encode(), diagnostic, 'unit-session')
        for diagnostic_bad in [b'', diagnostic + b' [agy] print timeout']:
            with self.subTest(diagnostic=diagnostic_bad), self.assertRaises(gate.AcceptanceFailure):
                agy_protocol.validate_l1_write_denial(json.dumps(value).encode(), diagnostic_bad, 'unit-session')
        for invalid in [b'[]', b'{', b'{"status":"SUCCESS","status":"SUCCESS"}', b'{"x":NaN}']:
            with self.subTest(invalid=invalid), self.assertRaises(gate.AcceptanceFailure):
                agy_protocol.validate_l1_write_denial(invalid, diagnostic, 'unit-session')


if __name__ == '__main__':
    unittest.main()
