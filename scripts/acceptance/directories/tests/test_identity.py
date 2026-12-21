"""Preserve directory identity through creation, transfer and removal."""

from pathlib import Path
import os
import stat
import sys
import tempfile
import unittest
from unittest.mock import patch

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.descriptors import closing_owned
from scripts.acceptance.directories import operations as directory_operations


class DirectoryIdentityTests(unittest.TestCase):
    def test_owner_settlement_retains_each_close_fault_in_the_private_exception_chain(self):
        owner_type = directory_operations.DirectoryOwner
        for operation in (owner_type.release, owner_type.clear, owner_type.rollback):
            with self.subTest(operation=operation.__name__), tempfile.TemporaryDirectory() as directory:
                root = Path(directory).resolve()
                owner = directory_operations.DirectoryOwner()
                token = owner.create("owned", root / "owned", root)
                child, parent = token.directory_fd, token.parent_fd
                first = OSError("first close fault")
                native_close = os.close

                def close(fd):
                    native_close(fd)
                    if fd == child:
                        raise first
                    if fd == parent:
                        raise OSError("second close fault")

                with patch.object(os, "close", side_effect=close), self.assertRaises(RuntimeError) as raised:
                    operation(owner)
                self.assertTrue(token.consumed)
                self.assertIn("first close fault", str(raised.exception))
                group = raised.exception.__cause__
                self.assertIsInstance(group, ExceptionGroup)
                assert isinstance(group, ExceptionGroup)
                self.assertEqual(group.exceptions, (first,))
                self.assertIn("second close fault", str(first.__notes__))

    def test_failed_consumption_attempts_both_pins_once_and_preserves_both_faults(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            owner = directory_operations.DirectoryOwner()
            token = owner.create("owned", root / "owned", root)
            pins = (token.directory_fd, token.parent_fd)
            native_close = os.close
            closed = []
            primary = OSError("directory pin fault")

            def close(fd):
                native_close(fd)
                closed.append(fd)
                if fd == pins[0]:
                    raise primary
                raise OSError("parent pin fault")

            try:
                with patch.object(os, "close", side_effect=close), self.assertRaises(OSError) as raised:
                    token.consume()
                self.assertIs(raised.exception, primary)
                self.assertIn("parent pin fault", str(primary.__notes__))
                self.assertEqual(closed, list(pins))
                self.assertTrue(token.consumed)
                with self.assertRaisesRegex(RuntimeError, "already consumed"):
                    token.consume()
            finally:
                for pin in pins:
                    if pin not in closed:
                        native_close(pin)

    def test_nested_creation_transfers_and_rolls_back_in_reverse_order(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-owner-") as directory:
            root = Path(directory)
            owner = directory_operations.DirectoryOwner()
            deepest = owner.create("nested", root / "a" / "b" / "c", root, parents=True)
            entries = owner.transfer()
            self.assertEqual(
                [entry.directory for entry in entries],
                [root / "a", root / "a" / "b", root / "a" / "b" / "c"],
            )
            removed = []
            with patch.object(directory_operations, "remove_owned_directory",
                              side_effect=lambda token: removed.append(token.directory)):
                directory_operations.rollback_owned_directories(entries)
            self.assertEqual(removed, [entry.directory for entry in reversed(entries)])
            self.assertTrue(deepest.directory.is_dir())
            for entry in entries:
                entry.consume()

    def test_replaced_directory_is_retained_and_cleanup_fails(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-owner-") as directory:
            root = Path(directory)
            owner = directory_operations.DirectoryOwner()
            token = owner.create("owned", root / "owned", root)
            token.directory.rename(root / "original")
            replacement = root / "owned"
            replacement.mkdir()
            with self.assertRaisesRegex(RuntimeError, "replaced"):
                directory_operations.remove_owned_directory(token)
            self.assertTrue(replacement.is_dir())

    def test_pinned_directory_rejects_unlink_recreate_for_create_and_adopt(self):
        operations = (
            ("remove", directory_operations.remove_owned_directory),
            ("clear", directory_operations.clear_owned_directory),
            ("release", directory_operations.release_owned_directory),
        )
        for factory_name in ("create", "adopt"):
            for operation_name, operation in operations:
                with self.subTest(factory=factory_name, operation=operation_name), \
                        tempfile.TemporaryDirectory(prefix="acceptance-owner-pinned-") as directory:
                    root = Path(directory)
                    owned = root / "owned"
                    owner = directory_operations.DirectoryOwner()
                    if factory_name == "create":
                        token = owner.create("owned", owned, root)
                    else:
                        owned.mkdir()
                        token = owner.adopt_created("owned", owned, root)
                    parent_fd = token.parent_fd
                    directory_fd = token.directory_fd

                    owned.rmdir()
                    owned.mkdir()
                    marker = owned / "replacement.txt"
                    marker.write_text("replacement", encoding="utf-8")
                    replacement = owned.stat()
                    self.assertNotEqual(
                        (replacement.st_dev, replacement.st_ino), token.identity,
                    )

                    with self.assertRaisesRegex(RuntimeError, "replaced"):
                        operation(token)

                    self.assertEqual(marker.read_text(encoding="utf-8"), "replacement")
                    with self.assertRaises(OSError):
                        os.fstat(directory_fd)
                    with self.assertRaises(OSError):
                        os.fstat(parent_fd)

    def test_symlink_replacement_is_retained_and_not_followed(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-owner-") as directory:
            root = Path(directory)
            outside = root / "outside"
            outside.mkdir()
            owner = directory_operations.DirectoryOwner()
            token = owner.create("owned", root / "owned", root)
            token.directory.rmdir()
            token.directory.symlink_to(outside, target_is_directory=True)
            with self.assertRaisesRegex(RuntimeError, "unsafe"):
                directory_operations.remove_owned_directory(token)
            self.assertTrue(outside.is_dir())

    def test_replaced_parent_is_retained_and_cleanup_fails(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-owner-") as directory:
            root = Path(directory)
            parent = root / "parent"
            parent.mkdir()
            owner = directory_operations.DirectoryOwner()
            token = owner.create("owned", parent / "owned", parent)
            parent.rename(root / "original-parent")
            parent.mkdir()
            with self.assertRaisesRegex(RuntimeError, "parent was replaced"):
                directory_operations.remove_owned_directory(token)
            self.assertTrue(parent.is_dir())

    def test_exact_owned_fifo_cleanup_removes_only_the_explicit_token(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-owned-fifo-") as directory:
            root = Path(directory)
            fifo = root / "lease.fifo"
            os.mkfifo(fifo, 0o600)
            parent_fd, parent_identity = directory_operations._open_parent_directory(root)
            entry_fd = os.open(fifo, os.O_RDONLY | os.O_NONBLOCK)
            with closing_owned(entry_fd, parent_fd):
                identity = fifo.lstat()
                self.assertTrue(directory_operations.remove_exact_owned_fifo(
                    parent_fd, entry_fd, fifo.name,
                    (identity.st_dev, identity.st_ino), parent_identity,
                ))
                os.fstat(entry_fd)
            self.assertFalse(fifo.exists())
            self.assertEqual(tuple(root.glob(".delegate-cleanup-*")), ())

    def test_exact_owned_fifo_replacement_is_retained(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-owned-fifo-replacement-") as directory:
            root = Path(directory)
            fifo = root / "lease.fifo"
            os.mkfifo(fifo, 0o600)
            original = fifo.lstat()
            parent_fd, parent_identity = directory_operations._open_parent_directory(root)
            entry_fd = os.open(fifo, os.O_RDONLY | os.O_NONBLOCK)
            with closing_owned(entry_fd, parent_fd):
                replacement_path = root / "replacement.fifo"
                os.mkfifo(replacement_path, 0o600)
                fifo.unlink()
                replacement_path.rename(fifo)
                replacement = fifo.lstat()
                with self.assertRaisesRegex(RuntimeError, "owned FIFO was replaced"):
                    directory_operations.remove_exact_owned_fifo(
                        parent_fd, entry_fd, fifo.name,
                        (original.st_dev, original.st_ino), parent_identity,
                    )
                self.assertEqual(
                    (fifo.stat().st_dev, fifo.stat().st_ino),
                    (replacement.st_dev, replacement.st_ino),
                )

    def test_recursive_directory_cleanup_still_rejects_unregistered_fifo(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-owned-fifo-reject-") as directory:
            root = Path(directory)
            owner = directory_operations.DirectoryOwner()
            token = owner.create("owned", root / "owned", root)
            os.mkfifo(token.directory / "lease.fifo", 0o600)
            with self.assertRaisesRegex(RuntimeError, "unsupported unsafe entry"):
                directory_operations.clear_owned_directory(token)
            retained = tuple(token.directory.glob(".delegate-cleanup-*/entry"))
            self.assertEqual(len(retained), 1)
            self.assertTrue(stat.S_ISFIFO(retained[0].stat().st_mode))

    def test_descendant_identity_failure_retains_ancestor(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-owner-ancestor-") as directory:
            root = Path(directory)
            owner = directory_operations.DirectoryOwner()
            parent = owner.create("parent", root / "parent", root)
            child = owner.create("child", parent.directory / "child", parent.directory)
            entries = owner.transfer()
            child.directory.rename(root / "old-child")
            child.directory.mkdir()
            with self.assertRaisesRegex(RuntimeError, "directory rollback failed"):
                directory_operations.rollback_owned_directories(entries)
            self.assertTrue(parent.directory.is_dir())
            self.assertTrue(child.directory.is_dir())

    def test_child_transfer_consumes_its_descriptor_and_leaves_parent_authority(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-owner-") as directory:
            root = Path(directory)
            parent_owner = directory_operations.DirectoryOwner()
            parent = parent_owner.create("capture root", root / "processes", root)
            child_owner = directory_operations.DirectoryOwner()
            child = child_owner.create("capture", parent.directory / "001", parent.directory)
            parent_descriptor = child.parent_fd
            directory_descriptor = child.directory_fd

            self.assertTrue(child_owner.transfer_child_to(parent))
            with self.assertRaises(OSError):
                os.fstat(parent_descriptor)
            with self.assertRaises(OSError):
                os.fstat(directory_descriptor)
            self.assertTrue(child.directory.is_dir())
            self.assertTrue(parent_owner.rollback())
            self.assertFalse(parent.directory.exists())

    def test_consumed_directory_token_cannot_be_reused_after_cleanup(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-owner-") as directory:
            root = Path(directory)
            owner = directory_operations.DirectoryOwner()
            token = owner.create("owned", root / "owned", root)

            self.assertTrue(directory_operations.remove_owned_directory(token))
            with self.assertRaisesRegex(RuntimeError, "already consumed"):
                directory_operations.remove_owned_directory(token)


if __name__ == "__main__":
    unittest.main()
