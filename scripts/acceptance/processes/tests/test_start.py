"""A failed start never loses ownership of captures or started children."""

from pathlib import Path
import sys
import unittest
from unittest.mock import patch

from scripts.acceptance.directories import operations as directories
from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.processes import operations as processes
from scripts.acceptance.testing.ownership import OwnershipFixture


class CompletedChild:
    """No subprocess: the fixture supplies an already observed child exit."""

    pid = 12345
    stdin = None

    def poll(self):
        return 0

    def wait(self):
        return 0


class ProcessOwnerTests(OwnershipFixture):
    def test_process_start_failure_rolls_back_only_its_capture_child(self):
        owner = directories.DirectoryOwner()
        captures = owner.create("captures", self.root / "processes", self.root)
        child = captures.directory / "child"
        with patch.object(processes, "write_json", side_effect=OSError("setup failed")), \
                patch.object(processes.subprocess, "Popen") as popen:
            with self.assertRaisesRegex(OSError, "setup failed"):
                processes.Process(child, [sys.executable, "-c", "pass"], self.root, {}, captures)
        popen.assert_not_called()
        self.assertFalse(child.exists())
        self.assertTrue(captures.directory.is_dir())
        owner.rollback()

    def test_popen_failure_retains_its_capture_as_unresolved_in_the_registry(self):
        owner = directories.DirectoryOwner()
        self.addCleanup(owner.release)
        book = processes.Processes(self.root / "processes", owner=owner)
        argv = [sys.executable, "-c", "pass"]
        # The fake raises from inside Popen and creates no child.
        with patch.object(processes.subprocess, "Popen", side_effect=OSError("errpipe read failed")):
            with self.assertRaisesRegex(OSError, "errpipe read failed"):
                book.start("uncertain", argv, self.root)
        child = book.directory / "001-uncertain"
        self.assertEqual(sorted(path.name for path in child.iterdir()),
                         ["invocation.json", "stderr", "stdout"])
        self.assertEqual(read_json(child / "invocation.json")["argv"], argv)
        self.assertEqual(book.entries, [])
        unresolved = [{"pid": None, "argv": argv, "directory": str(child)}]
        self.assertEqual(book.pending(), unresolved)
        self.assertEqual(book.drain(timeout=0), unresolved)
        self.assertFalse(book.finished_naturally())
        owner.rollback()

    def test_started_receipt_failure_keeps_the_child_in_the_single_registry(self):
        owner = directories.DirectoryOwner()
        book = processes.Processes(self.root / "processes", owner=owner)
        original = processes.write_json

        def write(path, value, replace=False):
            if Path(path).name == "started.json":
                raise OSError("started receipt failed")
            return original(path, value, replace=replace)

        with patch.object(processes.subprocess, "Popen", return_value=CompletedChild()):
            with patch.object(processes, "write_json", side_effect=write):
                with self.assertRaisesRegex(OSError, "started receipt failed"):
                    book.start("short", [sys.executable, "-c", "pass"], self.root)
        self.assertEqual(len(book.entries), 1)
        self.assertIsInstance(book.entries[0], processes.Process)
        self.assertEqual(book.entries[0].wait(), 0)
        self.assertTrue(book.finished_naturally())
        owner.rollback()


if __name__ == "__main__":
    unittest.main()
