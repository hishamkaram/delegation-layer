"""Check prepared runtime paths, ownership and setup rollback."""

import os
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

from scripts.acceptance.directories import finalization as directories_finalization
from scripts.acceptance.directories import operations as directories_operations
from scripts.acceptance.paths import operations as path_operations
from scripts.acceptance.provider_drivers.agy import runtime as agy_runtime
from scripts.acceptance.provider_drivers.agy import prepared as agy_prepared
from scripts.acceptance.provider_drivers.agy import runner as agy_runner
from scripts.acceptance.provider_drivers.agy.tests.book import ProcessBookFixture


class PreparedRootTests(ProcessBookFixture):
    def test_fresh_prepared_rolls_back_all_created_roots(self):
        with tempfile.TemporaryDirectory(prefix='agy-prepared-rollback-') as directory:
            root = Path(directory)
            workspace_parent = root / 'workspaces'
            state_parent = root / 'states'
            with patch.object(agy_prepared, 'DEFAULT_WORKSPACE_PARENT', workspace_parent), \
                    patch.object(agy_prepared, 'DEFAULT_STATE_PARENT', state_parent), \
                    patch.object(agy_prepared, 'reject_tmp'), \
                    patch.object(path_operations, 'reject_tmp'), \
                    patch.object(agy_prepared, 'reject_runtime_roots'), \
                    patch.object(agy_prepared, 'write_json',
                                 side_effect=OSError('injected prepared receipt failure')):
                with self.assertRaisesRegex(OSError, 'prepared receipt failure'):
                    gate.fresh_prepared()
            self.assertTrue(workspace_parent.is_dir())
            self.assertTrue(state_parent.is_dir())
            self.assertEqual(tuple(workspace_parent.iterdir()), ())
            self.assertEqual(tuple(state_parent.iterdir()), ())

    def test_concurrent_prepared_run_survives_other_run_finalization(self):
        with tempfile.TemporaryDirectory(prefix='agy-prepared-concurrent-') as directory:
            root = Path(directory)
            workspace_parent = root / 'workspaces'
            state_parent = root / 'states'
            evidence = root / 'evidence'
            with patch.object(agy_prepared, 'DEFAULT_WORKSPACE_PARENT', workspace_parent), \
                    patch.object(agy_prepared, 'DEFAULT_STATE_PARENT', state_parent), \
                    patch.object(agy_prepared, 'reject_tmp'), \
                    patch.object(path_operations, 'reject_tmp'), \
                    patch.object(agy_prepared, 'reject_runtime_roots'):
                first = gate.fresh_prepared('agy-first')
                second = gate.fresh_prepared('agy-second')
                evidence.mkdir()
                self.assertTrue(directories_finalization.finalize_acceptance_artifacts(
                    evidence, True, first.owned_directories, True))
                self.assertTrue(second.state.is_dir())
                self.assertTrue(second.workspace.is_dir())
                self.assertTrue(workspace_parent.is_dir())
                self.assertTrue(state_parent.is_dir())
                directories_operations.rollback_owned_directories(second.owned_directories)

    def test_linux_supervisor_parent_is_private_before_child_creation(self):
        with tempfile.TemporaryDirectory(prefix='agy-parent-unit-') as directory:
            root = Path(directory).resolve()
            parent = root / 'parent'
            parent.mkdir(mode=0o777)
            os.chmod(parent, 0o777)
            run = gate.NativeRun.__new__(gate.NativeRun)
            run.prepared = agy_prepared.Prepared.__new__(agy_prepared.Prepared)
            run.prepared.state = root
            run.prepared.data = {}
            run.output = root / 'evidence'
            with patch.object(sys, 'platform', 'linux'), \
                    patch.object(agy_runner, 'PUEUE_PARENT', parent), \
                    patch.object(path_operations, 'reject_tmp'), \
                    patch.object(agy_runner, 'write_json'), \
                    patch.object(agy_runner.tempfile, 'mkdtemp', side_effect=RuntimeError('child boundary')):
                with self.assertRaisesRegex(RuntimeError, 'child boundary'):
                    run.setup()
            self.assertEqual(parent.stat().st_mode & 0o777, 0o700)
            alias = root / 'alias'
            alias.symlink_to(parent, target_is_directory=True)
            with patch.object(sys, 'platform', 'linux'), \
                    patch.object(agy_runner, 'PUEUE_PARENT', alias), \
                    patch.object(path_operations, 'reject_tmp'), \
                    patch.object(agy_runner, 'write_json'), \
                    patch.object(agy_runner.tempfile, 'mkdtemp') as allocate:
                with self.assertRaisesRegex(gate.AcceptanceFailure, 'not a private directory'):
                    run.setup()
                allocate.assert_not_called()

    def test_runtime_roots_skip_only_disabled_go_cache(self):
        environment = {'HOME': '/controlled/home'}
        self.assertEqual(agy_runtime.provider_runtime_roots(environment),
                         agy_runtime.provider_runtime_roots(dict(environment, GOCACHE='off')))
        self.assertIn(Path('/controlled/cache'),
                      agy_runtime.provider_runtime_roots(dict(environment, GOCACHE='/controlled/cache')))

    def test_runtime_roots_include_native_discovery_selectors(self):
        environment = {
            'HOME': '/controlled/home',
            'XDG_CONFIG_HOME': '/controlled/config',
            'XDG_CONFIG_DIRS': os.pathsep.join(('/controlled/config-a', '/controlled/config-b')),
            'GEMINI_HOME': '/controlled/gemini',
            'AGY_HOME': '/controlled/agy',
        }
        roots = agy_runtime.provider_runtime_roots(environment)
        for root in ('/controlled/config', '/controlled/config-a', '/controlled/config-b',
                     '/controlled/gemini', '/controlled/agy'):
            self.assertIn(Path(root), roots)

    def test_prepared_evidence_excludes_unvalidated_receipt_data(self):
        prepared = gate.Prepared.__new__(gate.Prepared)
        prepared.data = {'envs': {'SECRET': 'must-not-persist'}, 'status': 'must-not-persist'}
        for field in ['workspace', 'scratch', 'state', 'nonce_file', 'inside', 'outside']:
            setattr(prepared, field, Path('/controlled') / field)
        prepared.briefs = {'L1': Path('/controlled/brief')}
        prepared.ids = {'L1': 'a' * 32}
        result = prepared.evidence_fields()
        self.assertNotIn('must-not-persist', json.dumps(result))
        self.assertEqual(result['workspace'], '/controlled/workspace')

    def test_canonical_temporary_aliases_are_rejected(self):
        paths = ['/tmp/evidence', '/var/tmp/evidence']
        if Path('/tmp').resolve() == Path('/private/tmp'):
            paths.append('/private/tmp/evidence')
        for path in paths:
            with self.subTest(path=path), self.assertRaises(gate.AcceptanceFailure):
                gate.reject_tmp(Path(path), 'evidence')

    def test_default_evidence_is_separate_from_disposable_state(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            prepared = agy_prepared.Prepared.__new__(agy_prepared.Prepared)
            prepared.state = root / "states" / "agy-run" / "state"
            with patch.object(gate, "DEFAULT_EVIDENCE_PARENT", root / "evidence"):
                output = gate.choose_output(prepared, None)
            self.assertEqual(output, root / "evidence" / "agy-run")
            self.assertNotIn(output, prepared.state.parents)

    def test_pueue_base_rolls_back_before_chmod_failure(self):
        with tempfile.TemporaryDirectory(prefix='agy-chmod-unit-') as directory:
            root = Path(directory).resolve(strict=True)
            parent = root / 'pueue'
            parent.mkdir()
            base = parent / 'dl-agy-created'
            run = gate.NativeRun.__new__(gate.NativeRun)
            run.prepared = agy_prepared.Prepared.__new__(agy_prepared.Prepared)
            run.prepared.state = root
            run.prepared.data = {}
            run.output = root / 'evidence'
            run.pueue_base = None
            run.pueue_owned_directories = ()

            def allocate(**_kwargs):
                base.mkdir()
                return str(base)

            original_chmod = os.fchmod

            def fail_base_chmod(fd, mode):
                if base.exists() and os.path.samestat(os.fstat(fd), base.stat()):
                    raise OSError('injected pueue chmod failure')
                return original_chmod(fd, mode)

            with patch.object(agy_runner, 'PUEUE_PARENT', parent), \
                    patch.object(path_operations, 'reject_tmp'), \
                    patch.object(agy_runner, 'write_json'), \
                    patch.object(agy_runner.tempfile, 'mkdtemp', side_effect=allocate), \
                    patch.object(os, 'fchmod', side_effect=fail_base_chmod):
                with self.assertRaisesRegex(OSError, 'pueue chmod failure'):
                    run.setup()

            self.assertFalse(base.exists())
            self.assertIsNone(run.pueue_base)
            self.assertEqual(run.pueue_owned_directories, ())


if __name__ == '__main__':
    unittest.main()
