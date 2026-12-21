"""Directory publication races and durable cleanup decisions."""

import os
import unittest
from unittest.mock import patch

from scripts.acceptance.directories import journal as journal
from scripts.acceptance.directories import operations as directories
from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.testing.ownership import OwnershipFixture
from scripts.acceptance.testing.resources import DirectoryPinOwner, open_descriptors


class DirectoryOwnerTests(OwnershipFixture):
    def test_rename_that_raises_after_publication_respects_the_callers_retention_choice(self):
        rename = directories._rename_noreplace
        for keep in (True, False):
            with self.subTest(keep=keep):
                owner = directories.DirectoryOwner()
                target = self.root / ("keep" if keep else "discard")
                before = open_descriptors()
                interruption = KeyboardInterrupt()

                def interrupted(*args):
                    rename(*args)
                    raise interruption

                with patch.object(directories, "_rename_noreplace", side_effect=interrupted), \
                        self.assertRaises(KeyboardInterrupt) as caught:
                    owner.create("provisional", target, self.root)
                self.assertIs(caught.exception, interruption)
                self.assertTrue(target.is_dir())
                with self.assertRaises(RuntimeError):
                    owner.clear()
                with self.assertRaises(RuntimeError):
                    owner.transfer()
                if keep:
                    owner.release()
                else:
                    owner.rollback()
                self.assertEqual(target.exists(), keep)
                self.assertEqual(open_descriptors(), before)

    def test_staging_cleanup_failure_preserves_both_errors_and_the_unclaimed_entry(self):
        owner = directories.DirectoryOwner()
        primary = OSError("failed publication")
        before = open_descriptors()

        def occupied(_source, name, _parent, _target):
            (self.root / name / "sentinel").write_text("unrelated")
            raise primary

        with patch.object(directories, "_rename_noreplace", side_effect=occupied), \
                self.assertRaises(OSError) as caught:
            owner.create("candidate", self.root / "candidate", self.root)
        self.assertIs(caught.exception, primary)
        self.assertTrue(any("cleanup failed" in note for note in primary.__notes__))
        with self.assertRaises(RuntimeError):
            owner.rollback()
        stage, = self.root.iterdir()
        self.assertEqual((stage / "sentinel").read_text(), "unrelated")
        self.assertEqual(open_descriptors(), before)

    def test_child_collision_revokes_recursive_authority_across_owners(self):
        root_owner, child_owner = directories.DirectoryOwner(), directories.DirectoryOwner()
        outer = root_owner.create("outer", self.root / "outer", self.root)
        inner = root_owner.create("inner", outer.directory / "inner", outer.directory)
        leaf = inner.directory / "foreign"
        leaf.mkdir()
        sentinel = leaf / "keep"
        sentinel.write_text("unrelated")
        with self.assertRaises(FileExistsError):
            child_owner.create_child("child", leaf, inner)
        child_owner.rollback()
        with self.assertRaises(RuntimeError):
            root_owner.clear()
        with self.assertRaises(RuntimeError):
            root_owner.transfer()
        with self.assertRaises(RuntimeError):
            root_owner.rollback()
        self.assertTrue(inner.consumed)
        self.assertTrue(outer.consumed)
        self.assertEqual(sentinel.read_text(), "unrelated")

    def test_failed_publication_sync_can_rollback_and_retry(self):
        owner = directories.DirectoryOwner()
        target = self.root / "owned"
        fault = OSError("parent sync refused")
        with patch.object(os, "fsync", side_effect=fault), self.assertRaises(OSError) as caught:
            owner.create("owned", target, self.root)
        self.assertIs(caught.exception, fault)
        owner.rollback()
        self.assertEqual(list(self.root.iterdir()), [])
        try:
            token = owner.create("owned", target, self.root)
            token.assert_live()
        finally:
            owner.rollback()
        self.assertFalse(target.exists())

    def test_nested_publication_refusal_protects_the_replacement_from_ancestor_rollback(self):
        target = self.root / "new-parent" / "owned"
        original = self.root / "original"
        native_sync = os.fsync
        fault = OSError("interrupted after publication")

        def swap_and_fail(descriptor):
            if target.exists() and not original.exists():
                target.rename(original)
                target.mkdir()
                (target / "keep").write_text("unrelated")
                raise fault
            return native_sync(descriptor)

        owner = directories.DirectoryOwner()
        with patch.object(os, "fsync", side_effect=swap_and_fail), self.assertRaises(OSError) as caught:
            owner.create("owned", target, self.root, parents=True)
        self.assertIs(caught.exception, fault)
        self.assertTrue(original.is_dir())
        self.assertTrue((target / "keep").is_file())
        with self.assertRaises(RuntimeError):
            owner.rollback()
        self.assertEqual((target / "keep").read_text(), "unrelated")
        self.assertTrue(original.is_dir())

    def test_directory_publication_does_not_replace_a_racing_destination(self):
        target = self.root / "owned"
        original = directories._rename_noreplace

        def occupy_then_publish(source_fd, source_name, destination_fd, destination_name):
            if destination_name == target.name:
                directories.os.mkdir(destination_name, dir_fd=destination_fd)
                (target / "keep").write_text("replacement", encoding="utf-8")
            return original(source_fd, source_name, destination_fd, destination_name)

        owner = directories.DirectoryOwner()
        with patch.object(directories, "_rename_noreplace", side_effect=occupy_then_publish):
            with self.assertRaises(FileExistsError):
                owner.create("owned", target, self.root)
        self.assertEqual((target / "keep").read_text(), "replacement")
        self.assertEqual(list(self.root.glob(".delegate-create-*")), [])

    def test_journal_write_failure_retains_the_exact_target(self):
        owner = directories.DirectoryOwner()
        token = owner.create("target", self.root / "target", self.root)
        identity = journal.directory_identity_record(token)
        owner.release()
        quarantine = self.root / "quarantine"
        quarantine.mkdir()
        record = self.root / "cleanup.json"
        with patch.object(journal, "write_json", side_effect=OSError("journal disk full")):
            with self.assertRaisesRegex(OSError, "journal disk full"):
                journal.prepare_directory_cleanup(record, "cleanup", identity, quarantine, "a" * 64)
        self.assertTrue((self.root / "target").is_dir())
        self.assertFalse(record.exists())
        self.assertEqual(list(quarantine.iterdir()), [])

    def test_cleanup_journal_replays_to_the_same_complete_record(self):
        owner = directories.DirectoryOwner()
        token = owner.create("target", self.root / "target", self.root)
        (token.directory / "payload").write_text("payload", encoding="utf-8")
        identity = journal.directory_identity_record(token)
        owner.release()
        quarantine = self.root / "quarantine"
        quarantine.mkdir()
        record = self.root / "cleanup.json"
        journal.prepare_directory_cleanup(record, "cleanup", identity, quarantine, "a" * 64)
        first = journal.resume_directory_cleanup(record, "a" * 64, identity)
        second = journal.resume_directory_cleanup(record, "a" * 64, identity)
        self.assertEqual(first, second)
        self.assertEqual(read_json(record)["state"], "complete")
        self.assertFalse((self.root / "target").exists())
        self.assertEqual(list(quarantine.iterdir()), [])

    def test_failed_parent_sync_after_stage_removal_leaves_rollback_unverified(self):
        owner = DirectoryPinOwner(self)
        target = self.root / "candidate"
        primary = OSError("publication refused")
        sync_fault = OSError("parent sync refused after removal")
        rename = directories._rename_noreplace
        before = open_descriptors()

        def refuse_publication(source_fd, source, parent_fd, destination):
            if destination == target.name:
                self.assertTrue((self.root / source).is_dir())
                raise primary
            return rename(source_fd, source, parent_fd, destination)

        def fail_after_removal(descriptor):
            self.assertTrue(os.path.samestat(os.fstat(descriptor), self.root.stat()))
            self.assertEqual(list(self.root.iterdir()), [])
            raise sync_fault

        with patch.object(directories, "_rename_noreplace", side_effect=refuse_publication), \
                patch.object(os, "fsync", side_effect=fail_after_removal), \
                self.assertRaises(OSError) as caught:
            owner.create("candidate", target, self.root)
        self.assertIs(caught.exception, primary)
        self.assertEqual(list(self.root.iterdir()), [])
        self.assertEqual(open_descriptors(), before)
        self.assertIn(str(sync_fault), " ".join(getattr(primary, "__notes__", ())))
        with self.assertRaises(RuntimeError):
            owner.rollback()

    def test_failed_publication_retires_only_the_original_empty_stage(self):
        for replace in (False, True):
            with self.subTest(replace=replace):
                before = open_descriptors()
                roots, children = DirectoryPinOwner(self), DirectoryPinOwner(self)
                path = self.root / ("swapped" if replace else "matched")
                parent = roots.create("namespace", path, self.root)
                target = path / "child"
                primary = OSError("publication refused")
                rename = directories._rename_noreplace
                discard = directories._discard_empty_creation
                staged = []

                def reject_child(source_fd, source, destination_fd, destination):
                    if destination == target.name:
                        raise primary
                    return rename(source_fd, source, destination_fd, destination)

                def before_discard(token, name):
                    stage = path / name
                    if replace:
                        stage.rename(self.root / "original")
                        stage.mkdir()
                    staged.append((stage, stage.stat()))
                    discard(token, name)

                with patch.object(directories, "_rename_noreplace", side_effect=reject_child), \
                        patch.object(directories, "_discard_empty_creation", side_effect=before_discard), \
                        self.assertRaises(OSError) as caught:
                    children.create_child("child", target, parent)
                self.assertIs(caught.exception, primary)
                (stage, identity), = staged
                self.assertFalse(target.exists())
                if replace:
                    self.assertTrue(stage.is_dir())
                    self.assertTrue(any("cleanup failed" in note for note in primary.__notes__))
                    with self.assertRaises(RuntimeError):
                        children.rollback()
                    with self.assertRaises(RuntimeError):
                        roots.rollback()
                    self.assertTrue((self.root / "original").is_dir())
                    self.assertTrue(os.path.samestat(stage.stat(), identity))
                else:
                    self.assertFalse(stage.exists())
                    children.rollback()
                    roots.rollback()
                    self.assertFalse(path.exists())
                self.assertEqual(open_descriptors(), before)


if __name__ == "__main__":
    unittest.main()
