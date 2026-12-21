"""Check child registration, bounded input and wait evidence."""

import os
from contextlib import redirect_stderr
import io
from pathlib import Path
import signal
import sys
import time
import unittest
from unittest.mock import patch
import scripts.acceptance.provider_drivers.agy.cli as gate

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from internal.lifetime.testsupport.interruption import capture_invocation
from scripts.acceptance.directories import operations as directories_operations
from scripts.acceptance.evidence import files as evidence_files
from scripts.acceptance.testing.fixture_cleanup import closing_preserving_primary
from scripts.acceptance.testing.resources import open_descriptors
from scripts.acceptance.processes import operations as process_operations
from scripts.acceptance.provider_drivers.agy import process_capture as agy_process_capture
from scripts.acceptance.provider_drivers.agy.tests.book import ObservedDaemon
from scripts.acceptance.provider_drivers.agy.tests.book import ProcessBookFixture


class CaptureOwnershipTests(ProcessBookFixture):
    def test_book_scope_joins_child_after_an_assertion_failure(self):
        with self.assertRaisesRegex(AssertionError, "injected early assertion"):
            with self.book_directory(prefix="agy-failed-assertion-") as (directory, make_book):
                book = make_book(directory / "processes")
                process = book.start("finite-child", [str(Path(sys.executable).resolve()),
                                     "-c", "import time; time.sleep(0.05)"], directory)
                self.fail("injected early assertion")
        self.assertEqual(process.process.returncode, 0)
        self.assertEqual(process.result["exit_code"], 0)
        self.assertFalse(directory.exists())

    def test_unresolved_wait_retains_evidence_consumes_pins_and_preserves_assertion(self):
        before = open_descriptors()
        primary = AssertionError("injected assertion with unresolved Wait")
        closure = gate.AcceptanceFailure("finite fake observation is unresolved")
        report = io.StringIO()
        with patch.object(process_operations.subprocess, "Popen",
                          side_effect=AssertionError("unexpected child launch")) as launch, \
                patch.object(process_operations.Process, "wait", side_effect=closure), \
                redirect_stderr(report), self.assertRaises(AssertionError) as raised:
            with self.book_directory(prefix="agy-unresolved-fake-") as (directory, make_book):
                identity = (directory.stat().st_dev, directory.stat().st_ino)

                def clean_retained():
                    if not directory.exists():
                        return
                    # The fake never launched a child; only this independent
                    # fact authorizes test-owned removal after retention.
                    launch.assert_not_called()
                    cleanup = directories_operations.DirectoryOwner()
                    token = cleanup.adopt_created("retained AGY fake fixture", directory, directory.parent)
                    if token.identity != identity:
                        cleanup.release()
                        self.fail("retained AGY fake fixture was replaced")
                    cleanup.rollback()

                self.addCleanup(clean_retained)
                book = make_book(directory / "processes")
                fake = ObservedDaemon(None)
                fake.result, fake.process = None, None
                book.entries.append(fake)
                raise primary
        launch.assert_not_called()
        self.assertIs(raised.exception, primary)
        cause = primary.__cause__
        if not isinstance(cause, BaseExceptionGroup):
            self.fail("unresolved closure did not preserve the original failure group")
        self.assertEqual(cause.exceptions, (closure,))
        self.assertEqual(report.getvalue(), f"AGY process test fixture retained: {directory}\n")
        self.assertTrue(directory.is_dir())
        self.assertEqual(open_descriptors(), before)
        clean_retained()
        self.assertFalse(directory.exists())
        self.assertEqual(open_descriptors(), before)

    def test_process_lifecycle_uses_shared_owner(self):
        self.assertIs(agy_process_capture.OwnedProcess, process_operations.Process)
        self.assertIs(agy_process_capture.ProcessBook.func, process_operations.Processes)

    def test_status_capture_never_persists_environment_values(self):
        with self.book_directory(prefix='agy-status-unit-') as (directory, make_book):
            root = Path(directory)
            marker = 'private-value-' + os.urandom(16).hex()
            environment = dict(os.environ, HARNESS_SECRET=marker)
            book = make_book(root / 'processes', environment)
            code = ('import json, os; print(json.dumps({"tasks": {"0": '
                    '{"status": {"Done": {}}, "envs": {"SECRET": os.environ["HARNESS_SECRET"] * 10000}}}}))')
            process = book.start('status', [str(Path(sys.executable).resolve()), '-c', code,
                                          'status', '--json'], root)
            process.wait(10)
            self.assertEqual(process.json(), {'tasks': {'0': {'status': {'Done': {}}}}})
            self.assertEqual(process.result['stdout_redaction'], 'pueue-status-envs')
            self.assertEqual(book.pending(), [])
            for artifact in book.directory.rglob('*'):
                if artifact.is_file():
                    self.assertNotIn(marker.encode(), artifact.read_bytes())

    def test_status_capture_rejects_invalid_or_excessive_output(self):
        cases = ['print("x" * 4096)', 'print(\'{"tasks":{},"tasks":{}}\')', 'print(\'{"tasks":{},"envs":{"key":NaN}}\')', 'print("{")']
        cases.append('import json; print(json.dumps({"tasks": {"0": {"command": "😀" * 100}}}, ensure_ascii=False))')
        for code in cases:
            with self.subTest(code=code), self.book_directory(prefix='agy-status-unit-') as (directory, make_book):
                root = Path(directory)
                book = make_book(root / 'processes')
                process = book.start('status', [str(Path(sys.executable).resolve()), '-c', code,
                                              'status', '--json'], root)
                with patch.object(agy_process_capture, 'MAX_STATUS_BYTES', 1024):
                    with self.assertRaises(gate.AcceptanceFailure):
                        process.wait(10)
                self.assertEqual(process.output(), b'')
                self.assertTrue(process.result['capture_error'])
                self.assertEqual(book.pending(), [])
                with self.assertRaises(gate.AcceptanceFailure):
                    process.json()

    def test_stdin_backpressure_is_bounded_and_closes_with_eof(self):
        with self.book_directory(prefix='agy-stdin-unit-') as (directory, make_book):
            root = Path(directory)
            book = make_book(root / 'processes')
            process = book.start(
                'closed-stdin', [str(Path(sys.executable).resolve()), '-c',
                                 'import time; time.sleep(0.2)'],
                root, stdin=b'x' * (8 * 1024 * 1024))
            started = time.monotonic()
            with self.assertRaises(gate.AcceptanceFailure):
                process.wait(0.05)
            self.assertLess(time.monotonic() - started, 1.0)
            self.assertTrue(process.process.stdin.closed)
            with self.assertRaises(gate.AcceptanceFailure):
                process.wait(2)
            self.assertFalse(process.result['stdin_complete'])
            self.assertEqual(book.pending(), [])

    def test_stdin_write_delivers_all_bytes_before_eof(self):
        with self.book_directory(prefix='agy-stdin-eof-unit-') as (directory, make_book):
            root = Path(directory)
            book = make_book(root / 'processes')
            process = book.run(
                'reads-stdin', [str(Path(sys.executable).resolve()), '-c',
                                'import sys; print(len(sys.stdin.buffer.read()))'],
                root, stdin=b'finite-input')
            self.assertTrue(process.result['stdin_complete'])
            self.assertEqual(process.result['stdin_bytes_sent'], len(b'finite-input'))
            self.assertEqual(process.output(), b'12\n')

    def test_agy_process_constructor_validation_uses_acceptance_failure(self):
        with self.book_directory(prefix='agy-process-validation-') as (directory, make_book):
            root = Path(directory)
            book = make_book(root / 'processes')
            with self.assertRaises(gate.AcceptanceFailure):
                book.start('relative', ['relative-executable'], root)

    def test_agy_wait_default_requires_zero_exit(self):
        with self.book_directory(prefix='agy-process-exit-') as (directory, make_book):
            root = Path(directory)
            book = make_book(root / 'processes')
            process = book.start(
                'failure', [str(Path(sys.executable).resolve()), '-c', 'raise SystemExit(3)'], root)
            with self.assertRaises(gate.AcceptanceFailure):
                process.wait(10)

    def test_expired_observation_keeps_one_actual_process(self):
        with self.book_directory(prefix='agy-harness-unit-') as (directory, make_book):
            root = Path(directory)
            book = make_book(root / 'processes')
            release_path = root / 'release'
            os.mkfifo(release_path, 0o600)
            code = (
                'import select, sys\n'
                'with open(sys.argv[1], "rb", buffering=0) as release:\n'
                '    if not select.select([release], [], [], 60)[0]:\n'
                '        raise SystemExit("fixture release was not received")\n'
                '    if release.read(1) != b"R":\n'
                '        raise SystemExit("invalid fixture release")\n'
                'print("complete")\n'
            )
            # start() syncs its receipt after spawning. Keep the real child
            # gated across that I/O instead of racing it against a fixed sleep.
            with release_path.open('r+b', buffering=0) as release:
                try:
                    process = book.start('finite-child', [str(Path(sys.executable).resolve()),
                                         '-c', code, str(release_path)], root)
                    with self.assertRaises(gate.AcceptanceFailure):
                        process.wait(0.001)
                    self.assertEqual(len(book.entries), 1)
                    self.assertEqual(book.pending()[0]['pid'], process.pid)
                finally:
                    release.write(b'R')
                    # start() retains ownership even if its post-start receipt
                    # fails. Release and drain that child on every exit path.
                    for owned in book.entries:
                        if getattr(owned, 'process', None) is not None:
                            owned.wait(10)
                    release_path.unlink()
            result = process.wait(10)
            self.assertEqual(result['exit_code'], 0)
            self.assertEqual(process.output(), b'complete\n')
            self.assertEqual(book.pending(), [])
            self.assertTrue((process.directory / 'observation-expired.json').is_file())
            self.assertTrue((process.directory / 'completed.json').is_file())

    def test_post_start_receipt_failure_keeps_child_owner(self):
        with self.book_directory(prefix='agy-harness-unit-') as (directory, make_book):
            book = make_book(Path(directory) / 'processes')
            original = evidence_files.write_json
            def fail_started(path, *args, **kwargs):
                if path.name == 'started.json':
                    raise OSError('injected start receipt failure')
                return original(path, *args, **kwargs)
            with patch.object(process_operations, 'write_json', side_effect=fail_started):
                with self.assertRaisesRegex(OSError, 'injected'):
                    book.start('finite-child', [str(Path(sys.executable).resolve()), '-c',
                               'import time; time.sleep(0.25)'], Path(directory))
            self.assertEqual(len(book.entries), 1)
            process = book.entries[0]
            self.assertIsNotNone(process.process)
            self.assertEqual(process.wait(10)['exit_code'], 0)
            self.assertEqual(book.pending(), [])

    def test_ownership_transfer_failure_keeps_child_owner(self):
        with self.book_directory(prefix='agy-harness-unit-') as (directory, make_book):
            root = Path(directory)
            book = make_book(root / 'processes')
            with patch.object(directories_operations.DirectoryOwner, 'transfer_child_to',
                              side_effect=OSError('injected ownership transfer failure')):
                with self.assertRaisesRegex(OSError, 'ownership transfer failure'):
                    book.start('finite-child', [str(Path(sys.executable).resolve()), '-c',
                               'pass'], root)
            self.assertEqual(len(book.entries), 1)
            process = book.entries[0]
            self.assertIsNotNone(process.process)
            self.assertEqual(process.wait(10)['exit_code'], 0)
            self.assertEqual(book.pending(), [])

    def test_process_book_collision_keeps_preexisting_capture(self):
        with self.book_directory(prefix='agy-collision-unit-') as (directory, make_book):
            root = Path(directory)
            book = make_book(root / 'processes')
            collision = book.directory / '001-collision'
            # The book never owns the competing capture, even during rollback.
            competitor = directories_operations.DirectoryOwner()
            with closing_preserving_primary(competitor.rollback):
                token = competitor.create("competing capture", collision, book.directory)
                sentinel = collision / 'preexisting.txt'
                sentinel.write_text('keep')

                with self.assertRaises(FileExistsError):
                    book.start('collision', [str(Path(sys.executable).resolve()), '-c', 'pass'], root)

                self.assertEqual(book.entries, [])
                token.assert_live()
                self.assertEqual(sentinel.read_text(), 'keep')
        self.assertFalse(root.exists())

    def test_pending_retains_signaled_child_as_unresolved(self):
        with self.book_directory(prefix='agy-signaled-unit-') as (directory, make_book):
            root = Path(directory)
            book = make_book(root / 'processes')
            command, trigger = capture_invocation()
            process = book.start('signaled', [str(Path(sys.executable).resolve()), *command[1:]], root, stdin=trigger)

            with self.assertRaises(gate.AcceptanceFailure):
                process.wait(10)
            pending = book.pending()

            self.assertEqual(len(pending), 1)
            self.assertEqual(pending[0]['pid'], process.pid)
            self.assertFalse(process.result['natural_wait'])
            self.assertEqual(process.result['exit_code'], -signal.SIGTERM)


if __name__ == '__main__':
    unittest.main()
