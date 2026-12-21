"""Retain process capture ownership across blocked or failed launches."""

from pathlib import Path
import os
import signal
import sys
import tempfile
import time
import unittest
from unittest.mock import patch

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from internal.lifetime.testsupport.interruption import capture_invocation
from scripts.acceptance.evidence import files as evidence_files
from scripts.acceptance.directories import finalization as directory_finalization
from scripts.acceptance.directories import operations as directory_operations
from scripts.acceptance.processes import operations as process_operations
from scripts.acceptance.testing.resources import track_directory_pins
from scripts.acceptance.testing.resources import open_descriptors


class ProcessCaptureTests(unittest.TestCase):
    def test_internal_capture_owner_rolls_back_before_construction_can_return(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            target = root / "captures"
            owners = []
            original = os.fsync

            class TrackedOwner(directory_operations.DirectoryOwner):
                def __init__(self):
                    super().__init__()
                    owners.append(self)

            fault = OSError("creation barrier failed")
            def refuse_publication(fd):
                if target.exists():
                    raise fault
                return original(fd)

            before = open_descriptors()
            try:
                with patch.object(process_operations, "DirectoryOwner", TrackedOwner), \
                        patch.object(os, "fsync", side_effect=refuse_publication), \
                        self.assertRaises(OSError) as caught:
                    process_operations.Processes(target, {})
                self.assertIs(caught.exception, fault)
                self.assertFalse(target.exists())
                self.assertEqual(open_descriptors(), before)
            finally:
                for owner in owners:
                    owner.rollback()

    def test_two_hundred_capture_lifecycles_do_not_leak_descriptors(self):
        descriptor_directory = Path("/proc/self/fd")
        if not descriptor_directory.is_dir():
            descriptor_directory = Path("/dev/fd")
        if not descriptor_directory.is_dir():
            self.skipTest("descriptor enumeration is unavailable")

        with tempfile.TemporaryDirectory(prefix="acceptance-owner-") as directory:
            root = Path(directory)
            before = len(os.listdir(descriptor_directory))
            for index in range(200):
                owner = directory_operations.DirectoryOwner()
                process_operations.Processes(root / f"processes-{index:03d}", {}, owner=owner)
                directory_operations.rollback_owned_directories(owner.transfer())
            after = len(os.listdir(descriptor_directory))
            self.assertLessEqual(after, before)

    def test_raw_capture_replacement_keeps_replacement_and_fails_finalizer(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-owner-") as directory:
            root = Path(directory)
            output = root / "evidence"
            output.mkdir()
            owner = directory_operations.DirectoryOwner()
            raw = owner.create("raw process captures", output / "processes", output)
            raw.directory.rename(output / "old-processes")
            replacement = output / "processes"
            replacement.mkdir()
            entries = owner.transfer()

            self.assertFalse(directory_finalization.finalize_acceptance_artifacts(
                output, True, entries, True, raw_process_captures_token=raw))
            self.assertTrue(replacement.is_dir())

    def test_process_setup_failures_remove_only_the_new_capture_directory(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-process-failure-") as directory:
            root = Path(directory)
            owner = directory_operations.DirectoryOwner()
            raw = owner.create("raw process captures", root / "processes", root)
            child = raw.directory / "001-failing"
            for failure in ("write", "open"):
                with self.subTest(failure=failure):
                    if child.exists():
                        child.rmdir()
                    if failure == "write":
                        operation = patch.object(process_operations, "write_json",
                                                 side_effect=OSError("setup write"))
                    else:
                        operation = patch.object(process_operations.Path, "open",
                                                 side_effect=OSError("setup open"))
                    with operation, patch.object(process_operations.subprocess, "Popen") as popen, \
                            self.assertRaises(OSError):
                        process_operations.Process(child, [sys.executable, "-c", "pass"], root, {}, raw)
                    popen.assert_not_called()
                    self.assertFalse(child.exists())
                    self.assertTrue(raw.directory.is_dir())
            owner.rollback()

    def test_uncertain_popen_failure_refuses_finalization_and_retains_capture(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-uncertain-start-") as directory:
            output = Path(directory) / "evidence"
            output.mkdir()
            owner = directory_operations.DirectoryOwner()
            raw = owner.create("raw process captures", output / "processes", output)
            track_directory_pins(self, (raw,))
            processes = process_operations.Processes(raw.directory, {}, capture_root=raw)
            # The fake raises from inside Popen and creates no child.
            with patch.object(process_operations.subprocess, "Popen", side_effect=OSError("errpipe")), \
                    self.assertRaisesRegex(OSError, "errpipe"):
                processes.start("uncertain", [sys.executable, "-c", "pass"], Path(directory))
            closed = not processes.drain(timeout=0) and processes.finished_naturally()
            self.assertFalse(closed)
            self.assertFalse(directory_finalization.finalize_acceptance_artifacts(
                output, closed, owner.transfer(), True, raw_process_captures_token=raw))
            self.assertTrue((raw.directory / "001-uncertain" / "invocation.json").is_file())

    def test_agy_start_receipt_failure_leaves_registry_owned_child(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-agy-start-") as directory:
            root = Path(directory)
            owner = directory_operations.DirectoryOwner()
            book = process_operations.Processes(root / "processes", {}, owner=owner)
            original = evidence_files.write_json

            def fail_started(path, value, replace=False):
                if Path(path).name == "started.json":
                    raise OSError("started receipt")
                return original(path, value, replace=replace)

            with patch.object(process_operations, "write_json", side_effect=fail_started), \
                    self.assertRaisesRegex(OSError, "started receipt"):
                book.start("short", [str(Path(sys.executable).resolve()), "-c", "pass"], root)
            self.assertEqual(len(book.entries), 1)
            process = book.entries[0]
            process.wait(10, expected=0)
            self.assertTrue(process.directory.is_dir())
            owner.rollback()

    def test_signaled_process_does_not_authorize_capture_cleanup(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-signal-") as directory:
            root = Path(directory)
            output = root / "evidence"
            output.mkdir()
            owner = directory_operations.DirectoryOwner()
            raw = owner.create("raw process captures", output / "processes", output)
            track_directory_pins(self, (raw,))
            processes = process_operations.Processes(raw.directory, {}, capture_root=raw)
            command, trigger = capture_invocation()
            process = processes.start("signaled", command, root, stdin=trigger)
            deadline = time.monotonic() + 5
            while process.poll() is None and time.monotonic() < deadline:
                time.sleep(0.01)
            self.assertIsNotNone(process.result)
            self.assertFalse(process.result["natural_wait"])
            self.assertEqual(process.result["exit_code"], -signal.SIGTERM)
            self.assertFalse(directory_finalization.finalize_acceptance_artifacts(
                output, False, owner.transfer(), True,
                raw_process_captures_token=raw))
            self.assertTrue(raw.directory.is_dir())


if __name__ == "__main__":
    unittest.main()
