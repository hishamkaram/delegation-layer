"""Evidence publication may consume only the file it staged."""

from __future__ import annotations

import os
from pathlib import Path
import stat
import tempfile
import unittest
from unittest.mock import patch

from scripts.acceptance.evidence import files
from scripts.acceptance.evidence import publication
from scripts.acceptance.testing.resources import open_descriptors


class PublicationTests(unittest.TestCase):
    def setUp(self) -> None:
        descriptors = open_descriptors()
        self.addCleanup(lambda: self.assertEqual(open_descriptors(), descriptors))
        directory = tempfile.TemporaryDirectory(prefix="evidence-publication-")
        self.addCleanup(directory.cleanup)
        self.base = Path(directory.name).resolve()
        self.parent = self.base / "journal"
        self.parent.mkdir()
        self.target = self.parent / "receipt.json"
        self.sync = os.fsync

    def stage(self) -> Path:
        candidates = [entry for entry in self.parent.iterdir()
                      if files.is_staging_file_for(self.target, entry.name)]
        self.assertEqual(len(candidates), 1)
        return candidates[0]

    def test_replaced_stage_cannot_change_permissions_or_publish_a_symlink(self) -> None:
        sentinel = self.base / "unrelated"
        sentinel.write_bytes(b"untouched")
        sentinel.chmod(0o640)

        def swap(descriptor: int) -> None:
            self.sync(descriptor)
            if stat.S_ISREG(os.fstat(descriptor).st_mode):
                stage = self.stage()
                stage.unlink()
                stage.symlink_to(sentinel)

        failure = None
        with patch.object(os, "fsync", side_effect=swap):
            try:
                files.write_bytes(self.target, b"candidate")
            except RuntimeError as error:
                failure = error
        self.assertEqual(stat.S_IMODE(sentinel.stat().st_mode), 0o640)
        self.assertFalse(files.path_present(self.target))
        self.assertEqual(self.stage().readlink(), sentinel)
        self.assertIsNotNone(failure)

    def test_replaced_parent_cannot_publish_a_foreign_stage(self) -> None:
        previous = self.base / "previous"

        def swap(descriptor: int) -> None:
            self.sync(descriptor)
            if stat.S_ISREG(os.fstat(descriptor).st_mode):
                name = self.stage().name
                self.parent.rename(previous)
                self.parent.mkdir()
                self.target.write_bytes(b"original")
                (self.parent / name).write_bytes(b"unrelated")

        failure = None
        with patch.object(os, "fsync", side_effect=swap):
            try:
                files.write_bytes(self.target, b"candidate", replace=True)
            except RuntimeError as error:
                failure = error
        self.assertEqual(self.target.read_bytes(), b"original")
        self.assertEqual(self.stage().read_bytes(), b"unrelated")
        self.assertEqual(list(previous.iterdir()), [])
        self.assertIsNotNone(failure)

    def test_reused_stage_name_survives_publication_and_sync_failure(self) -> None:
        for fail in (False, True):
            with self.subTest(parent_sync_failure=fail):
                target = self.parent / f"receipt-{fail}.json"
                stages: list[Path] = []
                failure = OSError("parent sync failed")

                def reuse(descriptor: int) -> None:
                    if stat.S_ISREG(os.fstat(descriptor).st_mode):
                        stages.extend(p for p in self.parent.iterdir()
                                      if files.is_staging_file_for(target, p.name))
                    else:
                        self.assertEqual(len(stages), 1)
                        self.assertEqual(target.read_bytes(), b"candidate")
                        stages[0].write_bytes(b"new occupant")
                        if fail:
                            raise failure
                    self.sync(descriptor)

                with patch.object(os, "fsync", side_effect=reuse):
                    if fail:
                        with self.assertRaises(OSError) as raised:
                            files.write_bytes(target, b"candidate")
                        self.assertIs(raised.exception, failure)
                    else:
                        files.write_bytes(target, b"candidate")
                self.assertEqual(len(stages), 1)
                self.assertTrue(stages[0].exists(), "new staging occupant was removed")
                self.assertEqual(stages[0].read_bytes(), b"new occupant")
                with self.assertRaises(FileExistsError):
                    files.write_bytes(target, b"retry")
                self.assertEqual(target.read_bytes(), b"candidate")
                self.assertEqual(stages[0].read_bytes(), b"new occupant")

    def test_interrupted_rename_never_removes_a_new_link_to_the_winner(self) -> None:
        rename = files._rename_noreplace
        interruption = KeyboardInterrupt("after rename")

        def publish(parent: int, name: str, destination: int, final: str) -> None:
            rename(parent, name, destination, final)
            os.link(self.target, self.parent / name)
            raise interruption

        with patch.object(files, "_rename_noreplace", side_effect=publish):
            with self.assertRaises(KeyboardInterrupt) as raised:
                files.write_bytes(self.target, b"candidate")
        self.assertIs(raised.exception, interruption)
        self.assertEqual(self.target.read_bytes(), b"candidate")
        self.assertTrue(self.stage().samefile(self.target))

    def test_file_sync_error_preserves_its_cause_and_all_close_failures(self) -> None:
        failure = OSError("content sync")
        close = os.close
        closed: list[int] = []

        def close_once(descriptor: int) -> None:
            held = os.fstat(descriptor)
            close(descriptor)
            if stat.S_ISREG(held.st_mode) or os.path.samestat(held, self.parent.stat()):
                closed.append(descriptor)
                raise OSError(f"close {descriptor}")

        with patch.object(os, "close", side_effect=close_once), \
                patch.object(os, "fsync", side_effect=failure), \
                self.assertRaises(OSError) as raised:
            files.write_bytes(self.target, b"candidate")
        self.assertIs(raised.exception, failure)
        self.assertEqual(len(set(closed)), 2)
        self.assertEqual(len(failure.__notes__), 2)
        for descriptor, note in zip(closed, failure.__notes__, strict=True):
            self.assertIn(f"close {descriptor}", note)
            with self.assertRaises(OSError):
                os.fstat(descriptor)
        self.assertEqual(list(self.parent.iterdir()), [])
        files.write_json(self.target, {"retry": True})
        self.assertEqual(files.read_json(self.target), {"retry": True})

    def test_failed_publication_reports_cleanup_refusal_and_retains_the_occupant(self) -> None:
        failure = OSError("publish")

        def refuse(parent: int, name: str, destination: int, final: str) -> None:
            stage = self.parent / name
            stage.unlink()
            stage.write_bytes(b"new occupant")
            raise failure

        with patch.object(files, "_rename_noreplace", side_effect=refuse), \
                self.assertRaises(OSError) as raised:
            files.write_bytes(self.target, b"candidate")
        self.assertIs(raised.exception, failure)
        self.assertFalse(self.target.exists())
        self.assertEqual(self.stage().read_bytes(), b"new occupant")
        self.assertTrue(any("identity changed" in note for note in failure.__notes__))

    def test_post_publish_replacement_cannot_be_acknowledged_as_our_receipt(self) -> None:
        def swap(descriptor: int) -> None:
            self.sync(descriptor)
            if stat.S_ISDIR(os.fstat(descriptor).st_mode):
                self.target.unlink()
                self.target.write_bytes(b"other receipt")

        with patch.object(os, "fsync", side_effect=swap), self.assertRaises(RuntimeError):
            files.write_bytes(self.target, b"candidate", replace=True)
        self.assertEqual(self.target.read_bytes(), b"other receipt")

    def test_create_once_collision_preserves_the_winner_and_explicit_replace_consumes_it(self) -> None:
        files.write_bytes(self.target, b"first")
        with self.assertRaises(FileExistsError):
            files.write_bytes(self.target, b"second")
        self.assertEqual(self.target.read_bytes(), b"first")
        files.write_bytes(self.target, b"second", replace=True)
        self.assertEqual(self.target.read_bytes(), b"second")
        self.assertEqual(stat.S_IMODE(self.target.stat().st_mode), 0o600)
        self.assertEqual(list(self.parent.iterdir()), [self.target])

    def test_staging_collision_skips_an_occupied_slot_without_altering_it(self) -> None:
        occupied = self.parent / ".receipt.json.occupied.staging"
        occupied.write_bytes(b"other writer")
        with patch.object(publication.secrets, "token_urlsafe", side_effect=("occupied", "available")):
            files.write_bytes(self.target, b"new")
        self.assertEqual(self.target.read_bytes(), b"new")
        self.assertEqual(occupied.read_bytes(), b"other writer")
        self.assertEqual(set(self.parent.iterdir()), {occupied, self.target})

    def test_close_failure_after_rename_retains_the_receipt_and_never_retries_a_descriptor(self) -> None:
        close = os.close
        attempts: list[int] = []
        failures = [OSError("close file"), OSError("close parent")]

        def fail_closed(descriptor: int) -> None:
            attempts.append(descriptor)
            close(descriptor)
            raise failures[len(attempts) - 1]

        with patch.object(os, "close", side_effect=fail_closed), self.assertRaises(OSError) as raised:
            files.write_bytes(self.target, b"published")
        self.assertIs(raised.exception, failures[0])
        self.assertTrue(any("close parent" in note for note in raised.exception.__notes__))
        self.assertEqual(len(attempts), 2)
        self.assertEqual(len(set(attempts)), 2)
        self.assertEqual(self.target.read_bytes(), b"published")
        with self.assertRaises(FileExistsError):
            files.write_bytes(self.target, b"retry")
        self.assertEqual(self.target.read_bytes(), b"published")

    def test_unproven_descriptor_during_cleanup_retains_stage_and_reports_both_failures(self) -> None:
        failure = OSError("write failed")
        fstat = os.fstat

        def refuse_stage_pin(descriptor: int) -> os.stat_result:
            held = fstat(descriptor)
            if stat.S_ISREG(held.st_mode):
                raise FileNotFoundError("pin lost")
            return held

        with patch.object(os, "write", side_effect=failure), \
                patch.object(os, "fstat", side_effect=refuse_stage_pin), \
                self.assertRaises(OSError) as raised:
            files.write_bytes(self.target, b"new")
        self.assertIs(raised.exception, failure)
        self.assertTrue(self.stage().is_file())
        self.assertFalse(self.target.exists())
        self.assertTrue(any("pin lost" in note for note in getattr(failure, "__notes__", [])))
