"""Require lease liveness throughout a timeout observation."""

import sys
from pathlib import Path
from contextlib import ExitStack
import stat
import tempfile
from unittest.mock import Mock, patch
import select

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.directories import operations as directories_operations
from scripts.acceptance.testing.resources import track_directory_pins
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.native.tests.leasefixture import TimeoutLeaseFixture


class NativeAcceptanceOracleTests(TimeoutLeaseFixture):
    def test_timeout_liveness_requires_exact_fifo_inode_and_distinct_ready_evidence(self):
        with tempfile.TemporaryDirectory(prefix="native-timeout-lease-ready-") as directory, ExitStack() as resources:
            operation = self._timeout_lease_operation(Path(directory), resources)
            parent = operation.timeout_state.leases["parent"]
            child = operation.timeout_state.leases["child"]
            parent_writer = self._timeout_writer(parent, resources)
            child_writer = self._timeout_writer(child, resources)
            try:
                parent_writer.write(parent.expected)
                child_writer.write(child.expected)
                self.assertTrue(operation._capture_timeout_liveness())
                receipt = read_json(operation.output / "timeout-liveness.json")
                self.assertTrue(receipt["ready"])
                self.assertFalse(receipt["closed"])
                self.assertNotEqual(parent.inode, child.inode)
                for name, lease in operation.timeout_state.leases.items():
                    metadata = lease.path.lstat()
                    self.assertEqual(metadata.st_dev, lease.device)
                    self.assertEqual(metadata.st_ino, lease.inode)
                    self.assertTrue(stat.S_ISFIFO(metadata.st_mode))
                    self.assertEqual(receipt["resources"][name]["inode"], lease.inode)
            finally:
                parent_writer.close()
                child_writer.close()
                operation._cleanup_timeout_leases()

    def test_timeout_liveness_rejects_marker_only_forgery(self):
        with tempfile.TemporaryDirectory(prefix="native-timeout-lease-marker-") as directory, ExitStack() as resources:
            operation = self._timeout_lease_operation(Path(directory), resources)
            parent = operation.timeout_state.leases["parent"]
            child = operation.timeout_state.leases["child"]
            parent_writer = self._timeout_writer(parent, resources)
            child_writer = self._timeout_writer(child, resources)
            try:
                parent_writer.write(parent.expected)
                child_writer.write(child.expected)
                parent_writer.close()
                child_writer.close()
                with self.assertRaisesRegex(AcceptanceFailure, "closed before"):
                    operation._capture_timeout_liveness()
                self.assertFalse((operation.output / "timeout-liveness.json").exists())
            finally:
                operation._cleanup_timeout_leases()

    def test_timeout_liveness_rejects_malformed_fifo_evidence(self):
        with tempfile.TemporaryDirectory(prefix="native-timeout-lease-malformed-") as directory, ExitStack() as resources:
            operation = self._timeout_lease_operation(Path(directory), resources)
            parent = operation.timeout_state.leases["parent"]
            writer = self._timeout_writer(parent, resources)
            try:
                writer.write(b"marker-only\n")
                with self.assertRaisesRegex(AcceptanceFailure, "malformed"):
                    operation._timeout_liveness_ready()
            finally:
                writer.close()
                operation._cleanup_timeout_leases()

    def test_timeout_liveness_marker_file_alone_is_not_readiness(self):
        with tempfile.TemporaryDirectory(prefix="native-timeout-lease-marker-file-") as directory, ExitStack() as resources:
            operation = self._timeout_lease_operation(Path(directory), resources)
            operation.timeout_state.marker_file.write_text("timeout-marker:forged\n")
            self.assertFalse(operation._timeout_liveness_ready())
            self.assertFalse((operation.output / "timeout-liveness.json").exists())
            operation._cleanup_timeout_leases()

    def test_timeout_liveness_one_side_eof_is_insufficient(self):
        with tempfile.TemporaryDirectory(prefix="native-timeout-lease-one-eof-") as directory, ExitStack() as resources:
            operation = self._timeout_lease_operation(Path(directory), resources)
            parent = operation.timeout_state.leases["parent"]
            child = operation.timeout_state.leases["child"]
            parent_writer = self._timeout_writer(parent, resources)
            child_writer = self._timeout_writer(child, resources)
            parent_writer.write(parent.expected)
            child_writer.write(child.expected)
            try:
                self.assertTrue(operation._capture_timeout_liveness())
                parent_writer.close()
                self.assertFalse(operation._timeout_liveness_closed())
                self.assertFalse(operation.timeout_state.leases["child"].eof)
            finally:
                child_writer.close()
                operation._cleanup_timeout_leases()

    def test_timeout_liveness_requires_both_fifo_eof_for_success(self):
        with tempfile.TemporaryDirectory(prefix="native-timeout-lease-both-eof-") as directory, ExitStack() as resources:
            operation = self._timeout_lease_operation(Path(directory), resources)
            parent = operation.timeout_state.leases["parent"]
            child = operation.timeout_state.leases["child"]
            parent_writer = self._timeout_writer(parent, resources)
            child_writer = self._timeout_writer(child, resources)
            parent_writer.write(parent.expected)
            child_writer.write(child.expected)
            try:
                self.assertTrue(operation._capture_timeout_liveness())
                parent_writer.close()
                child_writer.close()
                self.assertTrue(operation._timeout_liveness_closed())
                operation.wait_timeout_leases_closed()
                receipt = read_json(operation.output / "timeout-liveness.json")
                self.assertTrue(receipt["closed"])
                self.assertTrue(all(item["closed"] for item in receipt["resources"].values()))
            finally:
                operation._cleanup_timeout_leases()

    def test_timeout_liveness_observes_eof_without_a_poll_event(self):
        class SilentPoll:
            def register(self, _fd, _events):
                return None

            def poll(self, _timeout):
                return []

        with tempfile.TemporaryDirectory(prefix="native-timeout-lease-silent-eof-") as directory, ExitStack() as resources:
            operation = self._timeout_lease_operation(Path(directory), resources)
            parent = operation.timeout_state.leases["parent"]
            writer = self._timeout_writer(parent, resources)
            try:
                writer.write(parent.expected)
                parent.observe()
                self.assertTrue(parent.ready)
                self.assertFalse(parent.eof)
                writer.close()
                writer = None
                with patch.object(select, "poll", return_value=SilentPoll()):
                    parent.observe()
                self.assertTrue(parent.eof)
            finally:
                if writer is not None:
                    writer.close()
                operation._cleanup_timeout_leases()

    def test_timeout_liveness_cleanup_removes_only_owned_fifos_and_artifacts(self):
        with tempfile.TemporaryDirectory(prefix="native-timeout-lease-cleanup-") as directory, ExitStack() as resources:
            operation = self._timeout_lease_operation(Path(directory), resources)
            operation.timeout_state.marker_file.write_text("owned\n")
            operation.timeout_state.resume_file.write_text("owned\n")
            paths = [lease.path for lease in operation.timeout_state.leases.values()]

            self.assertTrue(operation._cleanup_timeout_leases())
            self.assertTrue(all(not path.exists() for path in paths))
            self.assertTrue(operation.timeout_state.directory.is_dir())
            self.assertFalse(operation.timeout_state.marker_file.exists())
            self.assertFalse(operation.timeout_state.resume_file.exists())
            self.assertTrue(all(lease.fd is None for lease in operation.timeout_state.leases.values()))

    def test_finalize_retains_timeout_leases_when_shutdown_is_unproven(self):
        with tempfile.TemporaryDirectory(prefix="native-timeout-finalize-retain-") as directory, ExitStack() as resources:
            root = Path(directory)
            operation = self._timeout_lease_operation(root, resources)
            base_owner = directories_operations.DirectoryOwner()
            operation.base_parent = root / "private"
            base_parent_token = base_owner.create(
                "private parent", operation.base_parent, root)
            track_directory_pins(self, (base_parent_token,))
            base_token = base_owner.create(
                "private base", operation.base_parent / "run", operation.base_parent)
            track_directory_pins(self, (base_token,))
            operation.base = base_token.directory
            operation.owned_directories = (
                *base_owner.transfer(), *operation.owned_directories,
            )
            operation.closed = False
            operation.safe_shutdown = Mock(return_value=False)
            try:
                self.assertFalse(operation.finalize(True))
                self.assertTrue(operation.timeout_state.directory.is_dir())
                self.assertTrue(all(lease.path.is_fifo()
                                    for lease in operation.timeout_state.leases.values()))
                receipt = read_json(operation.output / "cleanup.json")
                self.assertEqual(receipt["status"], "retained")
                self.assertFalse(receipt["supervisor_shutdown_observed"])
            finally:
                operation._cleanup_timeout_leases()

    def test_timeout_liveness_rejects_fifo_replacement_and_preserves_replacement(self):
        with tempfile.TemporaryDirectory(prefix="native-timeout-lease-replace-") as directory, ExitStack() as resources:
            operation = self._timeout_lease_operation(Path(directory), resources)
            parent = operation.timeout_state.leases["parent"]
            child = operation.timeout_state.leases["child"]
            parent_writer = self._timeout_writer(parent, resources)
            child_writer = self._timeout_writer(child, resources)
            parent_writer.write(parent.expected)
            child_writer.write(child.expected)
            replacement = parent.path
            try:
                self.assertTrue(operation._capture_timeout_liveness())
                replacement.unlink()
                replacement.write_text("replacement")
                with self.assertRaisesRegex(AcceptanceFailure, "replaced"):
                    operation._timeout_liveness_closed()
                self.assertTrue(replacement.is_file())
            finally:
                parent_writer.close()
                child_writer.close()
                operation._cleanup_timeout_leases()

    def test_timeout_liveness_rejects_an_extra_writer_until_it_closes(self):
        with tempfile.TemporaryDirectory(prefix="native-timeout-lease-extra-") as directory, ExitStack() as resources:
            operation = self._timeout_lease_operation(Path(directory), resources)
            parent = operation.timeout_state.leases["parent"]
            child = operation.timeout_state.leases["child"]
            parent_writer = self._timeout_writer(parent, resources)
            child_writer = self._timeout_writer(child, resources)
            extra_writer = None
            parent_writer.write(parent.expected)
            child_writer.write(child.expected)
            try:
                self.assertTrue(operation._capture_timeout_liveness())
                extra_writer = self._timeout_writer(child, resources)
                parent_writer.close()
                child_writer.close()
                self.assertFalse(operation._timeout_liveness_closed())
                extra_writer.close()
                extra_writer = None
                self.assertTrue(operation._timeout_liveness_closed())
            finally:
                if extra_writer is not None:
                    extra_writer.close()
                operation._cleanup_timeout_leases()

    def test_timeout_liveness_accepts_a_fragmented_marker_and_rejects_a_repeat(self):
        with tempfile.TemporaryDirectory(prefix="native-timeout-lease-repeat-") as directory, ExitStack() as resources:
            operation = self._timeout_lease_operation(Path(directory), resources)
            parent = operation.timeout_state.leases["parent"]
            writer = self._timeout_writer(parent, resources)
            try:
                split = len(parent.expected) // 2
                writer.write(parent.expected[:split])
                self.assertFalse(operation._timeout_liveness_ready())
                self.assertFalse(parent.ready)
                writer.write(parent.expected[split:])
                self.assertFalse(operation._timeout_liveness_ready())
                self.assertTrue(parent.ready)
                # A retried shell call reopens the same lease and repeats its marker.
                writer.close()
                writer = self._timeout_writer(parent, resources)
                writer.write(parent.expected)
                with self.assertRaisesRegex(AcceptanceFailure, "extra or malformed"):
                    operation._timeout_liveness_ready()
                self.assertFalse((operation.output / "timeout-liveness.json").exists())
            finally:
                writer.close()
                operation._cleanup_timeout_leases()

    def test_timeout_liveness_isolated_between_concurrent_acceptance_runs(self):
        with tempfile.TemporaryDirectory(prefix="native-timeout-lease-isolation-") as directory, ExitStack() as resources:
            root = Path(directory)
            first = self._timeout_lease_operation(root / "first", resources)
            second = self._timeout_lease_operation(root / "second", resources)
            first_parent = first.timeout_state.leases["parent"]
            first_child = first.timeout_state.leases["child"]
            parent_writer = self._timeout_writer(first_parent, resources)
            child_writer = self._timeout_writer(first_child, resources)
            try:
                parent_writer.write(first_parent.expected)
                child_writer.write(first_child.expected)
                self.assertTrue(first._capture_timeout_liveness())
                self.assertFalse(second._timeout_liveness_ready())
                self.assertNotEqual(first_parent.inode, second.timeout_state.leases["parent"].inode)
                forged = self._timeout_writer(second.timeout_state.leases["parent"], resources)
                try:
                    with self.assertRaisesRegex(AcceptanceFailure, "malformed"):
                        forged.write(first_parent.expected)
                        second._timeout_liveness_ready()
                finally:
                    forged.close()
            finally:
                parent_writer.close()
                child_writer.close()
                first._cleanup_timeout_leases()
                second._cleanup_timeout_leases()
