"""Serialize replay through terminal publication."""

from pathlib import Path
import sys
import threading
import unittest
from unittest.mock import patch

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.acceptance.testing.fixture_cleanup import closing_preserving_primary
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.acceptance.evidence import source as release_commands
from scripts.release_verification import storage as receipt_files
from scripts.release_tests.archive.fixture import ArchiveCase


class ReceiptSerializationTests(ArchiveCase):
    def test_release_receipt_serializes_replay_through_terminal_publication(self):
        original_write = receipt_files.write_receipt
        first_entered = threading.Event()
        release_first = threading.Event()
        second_started = threading.Event()
        second_done = threading.Event()
        results = []
        errors = []
        writes = []

        def pause_first_writer(path, receipt):
            name = threading.current_thread().name
            writes.append(name)
            if name == "release-first" and not first_entered.is_set():
                first_entered.set()
                if not release_first.wait(5):
                    raise RuntimeError("release receipt lock fixture timed out")
            return original_write(path, receipt)

        def run(name, started=None, done=None):
            try:
                if started is not None:
                    started.set()
                results.append((name, self.verify()))
            except BaseException as error:  # Preserve thread failures for the assertion.
                errors.append(error)
            finally:
                if done is not None:
                    done.set()

        def close_threads():
            release_first.set()
            faults = []
            for thread in started:
                try:
                    thread.join(10)
                except BaseException as fault:  # Every started writer still gets its own join attempt.
                    faults.append(fault)
            if faults:
                raise faults[0] if len(faults) == 1 else BaseExceptionGroup("release writer joins failed", faults)
            if any(thread.is_alive() for thread in started):
                raise release_commands.VerificationError(CommandFailure.TIMEOUT.value, "release-fixture-thread-join")

        started = []
        with patch.object(receipt_files, "write_receipt", side_effect=pause_first_writer):
            first = threading.Thread(target=run, args=("first",), name="release-first")
            second = threading.Thread(
                target=run, args=("second", second_started, second_done), name="release-second",
            )
            with closing_preserving_primary(lambda: self.tree.observe_operation(
                    close_threads, dependencies=self.containing, closure_required=True)):
                first.start()
                started.append(first)
                self.assertTrue(first_entered.wait(5))
                second.start()
                started.append(second)
                self.assertTrue(second_started.wait(5))
                self.assertFalse(second_done.wait(0.2))

        self.assertEqual(errors, [])
        self.assertEqual(sorted(results), [("first", 0), ("second", 0)])
        self.assertNotIn("release-second", writes)
        self.assertEqual((self.load_receipt()["stage"], self.load_receipt()["verdict"]),
                         ("complete", "pass"))


if __name__ == "__main__":
    unittest.main()
