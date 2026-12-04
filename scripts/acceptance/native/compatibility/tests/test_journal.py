"""The fixture owns validated nonce markers and its journal writer lease."""

from __future__ import annotations

import fcntl
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.evidence.bounded_files import BoundedReadError
from scripts.acceptance.native.compatibility import fixture as fixture_module
from scripts.acceptance.native.compatibility.fixture import CompatibilityFixture, FixtureError
from scripts.acceptance.native.compatibility.journal import Journal


NONCE = "b" * 32


class JournalTests(unittest.TestCase):
    def fixture(self) -> CompatibilityFixture:
        temporary = tempfile.TemporaryDirectory(prefix="fixture-journal-unit-")
        self.addCleanup(temporary.cleanup)
        parent = Path(temporary.name).resolve()
        owner = DirectoryOwner()
        self.addCleanup(owner.rollback)
        return CompatibilityFixture(owner.create("controlled fixture", parent / "fixture", parent), NONCE)

    def test_writer_holds_the_journal_lock_before_first_record_through_all_fixture_io(self) -> None:
        with tempfile.TemporaryDirectory(prefix="fixture-journal-unit-") as name:
            path = Path(name).resolve()
            with Journal(path, NONCE, "server") as journal:
                journal_path = next(path.glob("*.jsonl"))
                with journal_path.open("rb") as observer:
                    with self.assertRaises(BlockingIOError):
                        fcntl.flock(observer, fcntl.LOCK_SH | fcntl.LOCK_NB)
                journal.record("started")
                journal.create_once("disconnect.claim")
                journal.record("eof")
                records = [json.loads(line) for line in journal_path.read_bytes().splitlines()]
                self.assertEqual(records[0]["lease"], "flock-v1")
                self.assertNotIn("lease", records[1])
                with journal_path.open("rb") as observer:
                    with self.assertRaises(BlockingIOError):
                        fcntl.flock(observer, fcntl.LOCK_SH | fcntl.LOCK_NB)
            with journal_path.open("rb") as observer:
                fcntl.flock(observer, fcntl.LOCK_SH | fcntl.LOCK_NB)

    def test_disconnect_claim_is_derived_from_the_exact_existing_marker(self) -> None:
        with tempfile.TemporaryDirectory(prefix="fixture-journal-unit-") as name:
            path = Path(name).resolve()
            with Journal(path, NONCE, "server") as journal:
                self.assertFalse(journal.disconnect_claimed())
                self.assertTrue(journal.create_once("disconnect.claim"))
                self.assertTrue(journal.disconnect_claimed())
                self.assertFalse(journal.create_once("disconnect.claim"))
                journal.record("discovery-rejected", outcome="failed")
                journal.record("reconnected")

    def test_fixture_disconnect_observation_uses_the_same_nonce_authority(self) -> None:
        fixture = self.fixture()
        self.assertFalse(fixture.disconnect_claimed())
        with Journal(fixture.path, NONCE, "server") as journal:
            journal.create_once("disconnect.claim")
            self.assertTrue(fixture.disconnect_claimed())
        (fixture.path / "disconnect.claim").write_bytes(("c" * 32 + "\n").encode())
        with self.assertRaises(FixtureError):
            fixture.disconnect_claimed()

    def test_disconnect_claim_rejects_wrong_nonce_and_unsafe_sources(self) -> None:
        for kind in ("wrong-nonce", "oversized", "symlink", "directory"):
            with self.subTest(kind=kind), tempfile.TemporaryDirectory(prefix="fixture-journal-unit-") as name:
                path = Path(name).resolve()
                marker = path / "disconnect.claim"
                if kind == "wrong-nonce":
                    marker.write_bytes(("c" * 32 + "\n").encode())
                elif kind == "oversized":
                    marker.write_bytes(b"x" * 257)
                elif kind == "symlink":
                    target = path / "target"
                    target.write_bytes((NONCE + "\n").encode())
                    marker.symlink_to(target)
                else:
                    marker.mkdir()
                with Journal(path, NONCE, "server") as journal:
                    with self.assertRaises((FixtureError, BoundedReadError)):
                        journal.disconnect_claimed()

    def test_closed_reader_rejects_a_different_inode_returned_by_open(self) -> None:
        fixture = self.fixture()
        with Journal(fixture.path, NONCE, "server") as journal:
            journal.record("started")
        journal_path = next(fixture.path.glob("*.jsonl"))
        replacement = fixture.path.parent / "replacement"
        replacement.write_bytes(journal_path.read_bytes())
        real_open = fixture_module.os.open
        def replaced_open(path, flags, *args, **kwargs):
            return real_open(replacement if path == journal_path else path, flags, *args, **kwargs)
        with patch.object(fixture_module.os, "open", side_effect=replaced_open):
            with self.assertRaisesRegex(FixtureError, "identity"):
                fixture.closed_observations()

    def test_removing_the_closure_stamp_changes_the_immutable_observation(self) -> None:
        fixture = self.fixture()
        with Journal(fixture.path, NONCE, "server") as journal:
            journal.record("started")
        baseline = fixture.closed_observations()
        self.assertEqual(baseline[0].lease, "flock-v1")
        journal_path = next(fixture.path.glob("*.jsonl"))
        record = json.loads(journal_path.read_bytes())
        record.pop("lease")
        journal_path.write_bytes(json.dumps(record).encode() + b"\n")
        changed = fixture.observations()
        self.assertIsNone(changed[0].lease)
        self.assertNotEqual(changed, baseline)
        with self.assertRaisesRegex(FixtureError, "lease protocol"):
            fixture.closed_observations()

    def test_closed_reader_detects_inventory_changes_and_releases_every_lease(self) -> None:
        for change in ("new-instance", "replaced-instance"):
            with self.subTest(change=change):
                fixture = self.fixture()
                with Journal(fixture.path, NONCE, "server") as journal:
                    journal.record("started")
                real_read = fixture_module._read_journal_descriptor
                def changed_read(descriptor: int) -> bytes:
                    data = real_read(descriptor)
                    if change == "new-instance":
                        with Journal(fixture.path, NONCE, "server") as new:
                            new.record("started")
                    else:
                        target = next(fixture.path.glob("*.jsonl"))
                        replacement = fixture.path / "replacement"
                        replacement.write_bytes(data)
                        replacement.replace(target)
                    return data
                with patch.object(fixture_module, "_read_journal_descriptor", side_effect=changed_read):
                    with self.assertRaisesRegex(FixtureError, "inventory changed"):
                        fixture.closed_observations()
                for path in fixture.path.glob("*.jsonl"):
                    with path.open("rb") as observer:
                        fcntl.flock(observer, fcntl.LOCK_EX | fcntl.LOCK_NB)

    def test_closed_reader_retains_instance_and_byte_bounds(self) -> None:
        fixture = self.fixture()
        with Journal(fixture.path, NONCE, "server") as journal:
            journal.record("started")
        journal_path = next(fixture.path.glob("*.jsonl"))
        journal_path.write_bytes(b"x" * (fixture_module.MAX_JOURNAL_BYTES + 1))
        with self.assertRaisesRegex(FixtureError, "byte bound"):
            fixture.closed_observations()
        fixture = self.fixture()
        for _ in range(fixture_module.MAX_INSTANCES + 1):
            with Journal(fixture.path, NONCE, "server") as journal:
                journal.record("started")
        with self.assertRaisesRegex(FixtureError, "too many"):
            fixture.closed_observations()


if __name__ == "__main__":
    unittest.main()
