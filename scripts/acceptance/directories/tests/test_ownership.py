"""Require a durable cleanup journal before resuming directory removal."""

from pathlib import Path
import os
import sys
import tempfile
import threading
import unittest
from unittest.mock import patch

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence import files as evidence_files
from scripts.acceptance.directories import journal as directory_journal
from scripts.acceptance.directories import operations as directory_operations
from scripts.acceptance.testing.resources import DirectoryPinOwner


class DirectoryOwnershipTests(unittest.TestCase):
    def _prepared_cleanup(self, root: Path, name: str = "owned"):
        target = root / name
        quarantine_parent = root / "quarantine"
        quarantine_parent.mkdir()
        owner = DirectoryPinOwner(self)
        token = owner.create("owned", target, root)
        (target / "nested").mkdir()
        (target / "nested" / "payload.txt").write_text("payload", encoding="utf-8")
        identity = directory_journal.directory_identity_record(token)
        owner.release()
        journal = root / f"{name}.cleanup.json"
        authorization = "a" * 64
        directory_journal.prepare_directory_cleanup(
            journal, "test cleanup", identity, quarantine_parent, authorization,
        )
        return target, journal, authorization, identity

    def test_cleanup_preparation_has_no_unjournaled_filesystem_side_effect(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-cleanup-prepare-") as directory:
            root = Path(directory)
            target = root / "owned"
            quarantine_parent = root / "quarantine"
            quarantine_parent.mkdir()
            owner = DirectoryPinOwner(self)
            token = owner.create("owned", target, root)
            (target / "keep.txt").write_text("payload", encoding="utf-8")
            identity = directory_journal.directory_identity_record(token)
            owner.release()
            journal = root / "cleanup.json"

            with patch.object(evidence_files, "_rename_noreplace", side_effect=OSError("journal publish")), \
                    self.assertRaisesRegex(OSError, "journal publish"):
                directory_journal.prepare_directory_cleanup(
                    journal, "test cleanup", identity, quarantine_parent, "b" * 64,
                )
            self.assertEqual((target / "keep.txt").read_text(), "payload")
            self.assertEqual(list(quarantine_parent.iterdir()), [])
            self.assertFalse(journal.exists())
            self.assertEqual(list(root.glob(".cleanup.json.*.staging")), [])
            prepared = directory_journal.prepare_directory_cleanup(
                journal, "test cleanup", identity, quarantine_parent, "b" * 64,
            )
            self.assertEqual(prepared["state"], "prepared")

    def test_cleanup_retry_syncs_visible_journal_before_target_isolation(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-cleanup-durability-") as directory:
            root = Path(directory)
            source_parent = root / "source"
            quarantine_parent = root / "quarantine"
            journal_parent = root / "journals"
            source_parent.mkdir()
            quarantine_parent.mkdir()
            journal_parent.mkdir()
            target = source_parent / "owned"
            owner = DirectoryPinOwner(self)
            token = owner.create("owned", target, source_parent)
            (target / "payload.txt").write_text("payload", encoding="utf-8")
            identity = directory_journal.directory_identity_record(token)
            owner.release()
            journal = journal_parent / "cleanup.json"
            authorization = "c" * 64
            journal_parent_identity = (
                journal_parent.stat().st_dev, journal_parent.stat().st_ino,
            )
            original_fsync = os.fsync
            failed = False

            def fail_first_journal_parent_sync(descriptor):
                nonlocal failed
                opened = os.fstat(descriptor)
                if (not failed and journal.exists()
                        and (opened.st_dev, opened.st_ino) == journal_parent_identity):
                    failed = True
                    raise OSError("simulated journal directory sync failure")
                return original_fsync(descriptor)

            with patch.object(directory_journal.os, "fsync", side_effect=fail_first_journal_parent_sync), \
                    self.assertRaisesRegex(OSError, "journal directory sync failure"):
                directory_journal.prepare_directory_cleanup(
                    journal, "test cleanup", identity, quarantine_parent, authorization,
                )
            self.assertTrue(journal.is_file())
            self.assertTrue((target / "payload.txt").is_file())

            events = []
            original_rename = directory_operations._rename_noreplace

            def record_sync(descriptor):
                opened = os.fstat(descriptor)
                opened_identity = (opened.st_dev, opened.st_ino)
                if opened_identity == journal_parent_identity:
                    events.append("journal-parent-synced")
                elif journal.exists():
                    journal_metadata = journal.stat()
                    if opened_identity == (journal_metadata.st_dev, journal_metadata.st_ino):
                        events.append("journal-file-synced")
                return original_fsync(descriptor)

            def record_rename(source_fd, source_name, destination_fd, destination_name):
                if source_name == target.name:
                    events.append("target-isolated")
                return original_rename(
                    source_fd, source_name, destination_fd, destination_name,
                )

            with patch.object(directory_journal.os, "fsync", side_effect=record_sync), \
                    patch.object(directory_journal, "_rename_noreplace", side_effect=record_rename):
                directory_journal.prepare_directory_cleanup(
                    journal, "test cleanup", identity, quarantine_parent, authorization,
                )
                completed = directory_journal.resume_directory_cleanup(
                    journal, authorization, identity,
                )

            self.assertEqual(completed["state"], "complete")
            self.assertLess(events.index("journal-file-synced"),
                            events.index("journal-parent-synced"))
            self.assertLess(events.index("journal-parent-synced"),
                            events.index("target-isolated"))
            self.assertFalse(target.exists())

    def test_cleanup_journal_recovers_every_post_side_effect_crash_window(self):
        transitions = {
            "isolated": "prepared",
            "contents-removed": "isolated",
            "complete": "contents-removed",
        }
        for interrupted_state, durable_state in transitions.items():
            with self.subTest(state=interrupted_state), tempfile.TemporaryDirectory(
                    prefix="acceptance-cleanup-replay-") as directory:
                root = Path(directory)
                target, journal, authorization, identity = self._prepared_cleanup(root)
                original = evidence_files.write_json
                interrupted = False

                def interrupt_transition(path, value, replace=False):
                    nonlocal interrupted
                    if (not interrupted and replace
                            and isinstance(value, dict)
                            and value.get("state") == interrupted_state):
                        interrupted = True
                        raise OSError("simulated journal interruption")
                    return original(path, value, replace=replace)

                with patch.object(directory_journal, "write_json", side_effect=interrupt_transition), \
                        self.assertRaisesRegex(OSError, "simulated journal interruption"):
                    directory_journal.resume_directory_cleanup(journal, authorization, identity)
                self.assertEqual(
                    directory_journal.read_directory_cleanup(journal, authorization)["state"],
                    durable_state,
                )
                completed = directory_journal.resume_directory_cleanup(journal, authorization, identity)
                self.assertEqual(completed["state"], "complete")
                self.assertFalse(target.exists())
                self.assertFalse(Path(completed["quarantine"]["path"]).exists())

    def test_isolation_replay_syncs_both_recorded_parents(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-cleanup-sync-") as directory:
            root = Path(directory)
            _, journal, authorization, identity = self._prepared_cleanup(root)
            original_write = evidence_files.write_json
            interrupted = False

            def interrupt_isolated(path, value, replace=False):
                nonlocal interrupted
                if (not interrupted and replace and isinstance(value, dict)
                        and value.get("state") == "isolated"):
                    interrupted = True
                    raise OSError("isolation journal interruption")
                return original_write(path, value, replace=replace)

            with patch.object(directory_journal, "write_json", side_effect=interrupt_isolated), \
                    self.assertRaisesRegex(OSError, "isolation journal interruption"):
                directory_journal.resume_directory_cleanup(journal, authorization, identity)
            prepared = directory_journal.read_directory_cleanup(journal, authorization)
            synced = set()
            original_sync = os.fsync

            def record_sync(descriptor):
                metadata = os.fstat(descriptor)
                synced.add((metadata.st_dev, metadata.st_ino))
                return original_sync(descriptor)

            with patch.object(directory_journal.os, "fsync", side_effect=record_sync):
                directory_journal.resume_directory_cleanup(journal, authorization, identity)
            self.assertIn(
                (prepared["target"]["parent_device"], prepared["target"]["parent_inode"]),
                synced,
            )
            self.assertIn(
                (prepared["quarantine"]["parent_device"],
                 prepared["quarantine"]["parent_inode"]),
                synced,
            )

    def test_cleanup_journal_rejects_a_quarantine_bound_to_another_inode(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-cleanup-binding-") as directory:
            root = Path(directory)
            target, journal, authorization, identity = self._prepared_cleanup(root)
            unrelated = root / "unrelated"
            unrelated.mkdir()
            (unrelated / "keep.txt").write_text("retain", encoding="utf-8")
            value = evidence_files.read_json(journal)
            unrelated_stat = unrelated.stat()
            value["quarantine"]["device"] = unrelated_stat.st_dev
            value["quarantine"]["inode"] = unrelated_stat.st_ino
            evidence_files.write_json(journal, value, replace=True)

            with self.assertRaisesRegex(RuntimeError, "not bound to its target"):
                directory_journal.resume_directory_cleanup(journal, authorization, identity)
            self.assertTrue((target / "nested" / "payload.txt").is_file())
            self.assertEqual((unrelated / "keep.txt").read_text(), "retain")

    def test_cleanup_resume_rejects_a_journal_rebound_to_another_target(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-cleanup-rebound-") as directory:
            root = Path(directory)
            target, journal, authorization, expected_identity = self._prepared_cleanup(root)
            unrelated = root / "unrelated"
            unrelated.mkdir()
            marker = unrelated / "keep.txt"
            marker.write_text("retain", encoding="utf-8")
            owner = DirectoryPinOwner(self)
            token = owner.adopt_created("unrelated", unrelated, root)
            unrelated_identity = directory_journal.directory_identity_record(token)
            owner.release()
            value = evidence_files.read_json(journal)
            value["target"] = unrelated_identity
            value["quarantine"]["device"] = unrelated_identity["device"]
            value["quarantine"]["inode"] = unrelated_identity["inode"]
            evidence_files.write_json(journal, value, replace=True)

            with self.assertRaisesRegex(RuntimeError, "cleanup target identity changed"):
                directory_journal.resume_directory_cleanup(
                    journal, authorization, expected_identity,
                )
            self.assertTrue((target / "nested" / "payload.txt").is_file())
            self.assertEqual(marker.read_text(encoding="utf-8"), "retain")

    def test_cleanup_replay_retains_a_replacement_at_the_original_path(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-cleanup-replacement-") as directory:
            root = Path(directory)
            target, journal, authorization, identity = self._prepared_cleanup(root)
            with patch.object(directory_journal, "_cleanup_empty", side_effect=RuntimeError("pause")), \
                    self.assertRaisesRegex(RuntimeError, "pause"):
                directory_journal.resume_directory_cleanup(journal, authorization, identity)
            record = directory_journal.read_directory_cleanup(journal, authorization)
            self.assertEqual(record["state"], "isolated")
            target.mkdir()
            marker = target / "replacement.txt"
            marker.write_text("retain", encoding="utf-8")

            with self.assertRaisesRegex(RuntimeError, "occupied after isolation"):
                directory_journal.resume_directory_cleanup(journal, authorization, identity)
            self.assertEqual(marker.read_text(), "retain")
            self.assertTrue((Path(record["quarantine"]["path"]) / "nested" / "payload.txt").is_file())

    def test_cleanup_replay_retains_a_replaced_quarantine(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-cleanup-quarantine-") as directory:
            root = Path(directory)
            _, journal, authorization, identity = self._prepared_cleanup(root)
            with patch.object(directory_journal, "_cleanup_empty", side_effect=RuntimeError("pause")), \
                    self.assertRaisesRegex(RuntimeError, "pause"):
                directory_journal.resume_directory_cleanup(journal, authorization, identity)
            record = directory_journal.read_directory_cleanup(journal, authorization)
            quarantine = Path(record["quarantine"]["path"])
            original = root / "isolated-original"
            quarantine.rename(original)
            quarantine.mkdir()
            marker = quarantine / "replacement.txt"
            marker.write_text("retain", encoding="utf-8")

            with self.assertRaisesRegex(RuntimeError, "quarantine identity changed"):
                directory_journal.resume_directory_cleanup(journal, authorization, identity)
            self.assertEqual(marker.read_text(), "retain")
            self.assertTrue((original / "nested" / "payload.txt").is_file())

    def test_cleanup_journal_serializes_concurrent_resumers(self):
        with tempfile.TemporaryDirectory(prefix="acceptance-cleanup-concurrent-") as directory:
            root = Path(directory)
            target, journal, authorization, identity = self._prepared_cleanup(root)
            entered = threading.Event()
            proceed = threading.Event()
            original = directory_journal._cleanup_empty
            results = []
            errors = []

            def pause_once(value):
                if not entered.is_set():
                    entered.set()
                    if not proceed.wait(5):
                        raise RuntimeError("concurrent cleanup fixture timed out")
                return original(value)

            def resume():
                try:
                    results.append(directory_journal.resume_directory_cleanup(
                        journal, authorization, identity,
                    ))
                except BaseException as error:  # Preserve thread errors for the assertion.
                    errors.append(error)

            with patch.object(directory_journal, "_cleanup_empty", side_effect=pause_once):
                first = threading.Thread(target=resume)
                second = threading.Thread(target=resume)
                started = []
                try:
                    first.start()
                    started.append(first)
                    self.assertTrue(entered.wait(5))
                    second.start()
                    started.append(second)
                    self.assertTrue(second.is_alive())
                finally:  # Release, then join every started worker before the patch and temporary root exit.
                    proceed.set()
                    for worker in started:
                        worker.join()

            self.assertEqual(errors, [])
            self.assertEqual([result["state"] for result in results], ["complete", "complete"])
            self.assertFalse(target.exists())


if __name__ == "__main__":
    unittest.main()
