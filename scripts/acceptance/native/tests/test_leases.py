"""Exercise timeout lease construction, failure cleanup and setup races."""

import sys
from pathlib import Path
from argparse import Namespace
from contextlib import ExitStack
import os
import tempfile
from types import SimpleNamespace
from unittest.mock import patch
import scripts.acceptance.native.lifecycle as acceptance_lifecycle

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.directories import operations as directories_operations
from scripts.acceptance.native.tests.support import adjacent_runner_bundle
from scripts.acceptance.native import workflow as gate
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native.errors import BlockedFailure
from scripts.acceptance.native.timeouts import TimeoutFifoLease
from scripts.acceptance.native.timeouts import TimeoutLeaseOwner
from scripts.acceptance.native.timeouts import _TimeoutLeaseSetupError
from scripts.acceptance.native.tests.leasefixture import TimeoutLeaseFixture


class TimeoutAcquisitionTests(TimeoutLeaseFixture):
    def test_timeout_fixture_closes_readers_and_writer_after_early_assertion(self):
        with self.assertRaisesRegex(AssertionError, "injected early assertion"):
            with tempfile.TemporaryDirectory(prefix="timeout-failed-assertion-") as directory, ExitStack() as resources:
                operation = self._timeout_lease_operation(Path(directory), resources)
                leases = list(operation.timeout_state.leases.values())
                writer = self._timeout_writer(leases[0], resources)
                self.fail("injected early assertion")
        self.assertTrue(writer.closed)
        self.assertTrue(all(lease.fd is None for lease in leases))
        self.assertFalse(Path(directory).exists())

    def test_timeout_fixture_closes_first_reader_when_second_acquisition_fails(self):
        opened = []
        constructor = TimeoutFifoLease

        def acquire(*args):
            if opened:
                raise OSError("injected second FIFO acquisition failure")
            lease = constructor(*args)
            opened.append(lease)
            return lease

        with self.assertRaisesRegex(OSError, "second FIFO acquisition failure"):
            with tempfile.TemporaryDirectory(prefix="timeout-partial-acquisition-") as directory, \
                    ExitStack() as resources, patch("scripts.acceptance.native.timeouts.TimeoutFifoLease", side_effect=acquire):
                self._timeout_lease_operation(Path(directory), resources)
        self.assertEqual(len(opened), 1)
        self.assertIsNone(opened[0].fd)
        self.assertFalse(Path(directory).exists())

    def test_timeout_constructor_preserves_primary_fault_and_reports_reader_close_fault(self):
        opened = []
        constructor = TimeoutFifoLease
        primary = OSError("injected second FIFO acquisition failure")
        cleanup_error = OSError("reader close fault")
        with tempfile.TemporaryDirectory(prefix="timeout-partial-close-fault-") as directory, ExitStack() as resources:
            owner = directories_operations.DirectoryOwner()
            resources.callback(owner.release)

            def acquire(*args):
                if opened:
                    raise primary
                lease = constructor(*args)
                resources.callback(lease.close)  # Original closer remains the test's final recovery owner.
                resources.enter_context(patch.object(lease, "close", side_effect=cleanup_error))
                opened.append(lease)
                return lease

            with patch("scripts.acceptance.native.timeouts.TimeoutFifoLease", side_effect=acquire), \
                    self.assertRaises(_TimeoutLeaseSetupError) as caught:
                TimeoutLeaseOwner(Path(directory), True, owner)
            self.assertIs(caught.exception.__cause__, primary)
            self.assertIs(caught.exception.owner.leases["parent"], opened[0])
            self.assertEqual(caught.exception.cleanup_failures, (cleanup_error,))
            self.assertIsNotNone(opened[0].fd)
            self.assertTrue(opened[0].path.is_fifo())
            self.assertIn(str(opened[0].path.parent), str(caught.exception))
        self.assertIsNone(opened[0].fd)

    def test_native_constructor_retains_timeout_ancestors_when_reader_close_is_unproven(self):
        with tempfile.TemporaryDirectory(prefix="native-timeout-constructor-retain-") as directory:
            root = Path(directory)
            output, home = root / "evidence", root / "home"
            output.mkdir()
            delegate, runner = adjacent_runner_bundle(root)
            args = Namespace(
                provider="opencode:run", mode="workspace-write", scenario="timeout-resume",
                discover_models=False, output=str(output), delegate=str(delegate), runner=str(runner),
                pueue="/bin/sh", pueued="/bin/sh", provider_executable="/bin/sh", model=None, effort=None)
            opened = []
            constructor, close = TimeoutFifoLease, os.close
            primary = OSError("injected second FIFO acquisition failure")
            close_error = OSError("injected result after native close")
            faulted = False
            selected_fd = None

            def acquire(*arguments):
                nonlocal selected_fd
                if opened:
                    raise primary
                lease = constructor(*arguments)
                opened.append(lease)
                selected_fd = lease.fd
                return lease

            # Retain the observed number before close() retires it.
            def report_after_close(fd):
                nonlocal faulted
                close(fd)
                if selected_fd is not None and fd == selected_fd and not faulted:
                    faulted = True
                    raise close_error

            before_descriptors = len(os.listdir("/dev/fd"))
            with patch.object(Path, "home", return_value=home), \
                    patch.object(gate, "reject_tmp"), patch.object(gate, "require_discovery"), \
                    patch.object(acceptance_lifecycle, "require_native_cleanup_observers", return_value=root), \
                    patch("scripts.acceptance.native.timeouts.TimeoutFifoLease", side_effect=acquire), \
                    patch("scripts.acceptance.native.timeouts.os.close", side_effect=report_after_close), \
                    self.assertRaises(_TimeoutLeaseSetupError) as caught:
                gate.NativeAcceptance(args)
            partial = caught.exception
            self.assertIs(partial.__cause__, primary)
            self.assertEqual(partial.cleanup_failures, (close_error,))
            self.assertTrue(partial.owner.directory.is_dir())
            self.assertTrue(partial.owner.directory.parent.is_dir())
            self.assertTrue(partial.owner.directory.parent.parent.is_dir())
            self.assertTrue(opened[0].path.is_fifo())
            self.assertFalse(partial.owner.cleanup())
            self.assertTrue(opened[0].path.is_fifo())
            self.assertTrue(faulted)
            self.assertEqual(len(os.listdir("/dev/fd")), before_descriptors)
            # The injected failure followed a real successful close, and no
            # process was launched. Only that proof permits final test disposal.

    def test_timeout_cleanup_reports_close_error_without_retrying_a_retired_descriptor(self):
        # The fault occurs after a real successful native close. This independent
        # proof permits this test's final TemporaryDirectory disposal; the
        # production owner must still retain uncertainty on every cleanup retry.
        with self.assertRaisesRegex(OSError, "injected result after native close"):
            with tempfile.TemporaryDirectory(prefix="timeout-reader-close-error-") as directory, ExitStack() as resources:
                operation = self._timeout_lease_operation(Path(directory), resources)
                parent = operation.timeout_state.leases["parent"]
                descriptor = parent.fd
                close = os.close
                attempts = []

                def close_then_report_error(fd):
                    attempts.append(fd)
                    close(fd)
                    if fd == descriptor:
                        raise OSError("injected result after native close")

                with patch("scripts.acceptance.native.timeouts.os.close", side_effect=close_then_report_error):
                    self.assertFalse(operation._cleanup_timeout_leases())
                    self.assertFalse(operation._cleanup_timeout_leases())
                    with self.assertRaisesRegex(OSError, "injected result after native close"):
                        parent.close()
                self.assertEqual(attempts.count(descriptor), 1)
                self.assertIsNone(parent.fd)
                self.assertTrue(parent.path.is_fifo())
                self.assertIsNone(operation.timeout_state.leases["child"].fd)
                self.assertFalse(operation.timeout_state.leases["child"].path.exists())

    def test_timeout_liveness_fifo_unavailability_is_blocked(self):
        with tempfile.TemporaryDirectory(prefix="native-timeout-lease-platform-") as directory:
            root = Path(directory)
            with patch.object(sys, "platform", "freebsd"):
                with self.assertRaises(BlockedFailure):
                    TimeoutFifoLease(root / "unsupported.fifo", "timeout", "ready")

    def test_timeout_liveness_setup_allows_slow_queued_and_running_startup(self):
        task_id = "e" * 32
        clock = [0.0]
        statuses = []

        def status(_name, observed_task, expected, timeout):
            self.assertEqual(observed_task, task_id)
            self.assertEqual(expected, {0, 1})
            self.assertGreater(timeout, 0)
            statuses.append("queued" if len(statuses) % 2 == 0 else "running")
            return {"liveness": "running", "publication": "pending",
                    "status": statuses[-1]}

        def sleep(delay):
            clock[0] += delay

        operation = object.__new__(gate.NativeAcceptance)
        operation.root_id = "a" * 32
        self.enterContext(patch.object(operation, "ops", SimpleNamespace(root_id=None, status=status), create=True))
        operation.output = Path(tempfile.gettempdir())
        operation.timeout_state = self._timeout_owner(lambda _output: clock[0] >= 31.0)

        operation.record_timeout_liveness(
            task_id, timeout=40.0, sleep_fn=sleep, monotonic_fn=lambda: clock[0])

        self.assertGreaterEqual(clock[0], 31.0)
        self.assertGreaterEqual(len(statuses), 6)
        self.assertEqual(operation.ops.root_id, operation.root_id)

    def test_timeout_liveness_setup_reports_terminal_delegate_state_immediately(self):
        task_id = "f" * 32
        clock = [0.0]

        def status(_name, observed_task, expected, timeout):
            self.assertEqual(observed_task, task_id)
            self.assertEqual(expected, {0, 1})
            self.assertGreater(timeout, 0)
            return {
                "liveness": "ended", "publication": "rejected", "status": "failed",
                "failure": {"code": "provider_failed", "stage": "run-provider",
                            "next_action": "stop_and_report"},
            }

        operation = object.__new__(gate.NativeAcceptance)
        operation.root_id = "a" * 32
        self.enterContext(patch.object(operation, "ops", SimpleNamespace(root_id=None, status=status), create=True))
        operation.output = Path(tempfile.gettempdir())
        operation.timeout_state = self._timeout_owner(lambda _output: False)

        with self.assertRaisesRegex(
                AcceptanceFailure,
                "ended before both liveness leases.*failure.code='provider_failed'"):
            operation.record_timeout_liveness(
                task_id, timeout=40.0, sleep_fn=lambda delay: clock.__setitem__(0, clock[0] + delay),
                monotonic_fn=lambda: clock[0])

        self.assertEqual(clock[0], 0.0)

    def test_timeout_liveness_setup_stops_on_durable_timeout_state(self):
        task_id = "1" * 32
        clock = [0.0]

        def status(_name, observed_task, expected, timeout):
            self.assertEqual(observed_task, task_id)
            self.assertEqual(expected, {0, 1})
            self.assertGreater(timeout, 0)
            return {"liveness": "undetermined", "publication": "pending",
                    "status": "timed_out"}

        operation = object.__new__(gate.NativeAcceptance)
        operation.root_id = "a" * 32
        self.enterContext(patch.object(operation, "ops", SimpleNamespace(root_id=None, status=status), create=True))
        operation.output = Path(tempfile.gettempdir())
        operation.timeout_state = self._timeout_owner(lambda _output: False)

        with self.assertRaisesRegex(
                AcceptanceFailure,
                "ended before both liveness leases.*status='timed_out'"):
            operation.record_timeout_liveness(
                task_id, timeout=40.0, sleep_fn=lambda delay: clock.__setitem__(0, clock[0] + delay),
                monotonic_fn=lambda: clock[0])

        self.assertEqual(clock[0], 0.0)

    def test_timeout_liveness_setup_uses_one_bounded_deadline(self):
        task_id = "0" * 32
        clock = [0.0]
        calls = []

        def status(_name, observed_task, expected, timeout):
            self.assertEqual(observed_task, task_id)
            self.assertEqual(expected, {0, 1})
            self.assertGreater(timeout, 0)
            self.assertLessEqual(timeout, 3.0 - clock[0])
            calls.append((clock[0], timeout))
            clock[0] += 0.4
            return {"liveness": "running", "publication": "pending"}

        def sleep(delay):
            clock[0] += delay

        operation = object.__new__(gate.NativeAcceptance)
        operation.root_id = "a" * 32
        self.enterContext(patch.object(operation, "ops", SimpleNamespace(root_id=None, status=status), create=True))
        operation.output = Path(tempfile.gettempdir())
        operation.timeout_state = self._timeout_owner(lambda _output: False)

        with self.assertRaisesRegex(AcceptanceFailure, "bounded deadline"):
            operation.record_timeout_liveness(
                task_id, timeout=3.0, sleep_fn=sleep, monotonic_fn=lambda: clock[0])

        self.assertEqual(len(calls), 1)
        self.assertLessEqual(clock[0], 3.0)
