"""Bounded timeout, process and state snapshots."""

from __future__ import annotations

import errno
from pathlib import Path
import os
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

repository_root = str(Path(__file__).resolve().parents[3])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.release_verification.candidate_install import stall


class StallSnapshotTests(unittest.TestCase):
    """The snapshot's bounds and its isolation of each observation's fault."""

    def test_a_stack_dump_is_kept_from_its_marker_and_bounded(self):
        tail = stall.STACK_DUMP_MARKER + b"x" * (stall.STACK_DUMP_LIMIT + 10)
        recorded = stall.stack_dump(b"earlier output\n" + tail)
        self.assertEqual(recorded, {"present": True, "bytes": len(tail), "truncated": True,
                                    "text": tail[:stall.STACK_DUMP_LIMIT].decode("utf-8")})
        self.assertEqual(stall.stack_dump(b"no runtime dump here\n"), {"present": False})

    def test_a_command_path_with_spaces_keeps_only_its_name(self):
        rows = stall.supervisor_processes("  7  1 S  01:02 -  /Applications/Dev Tools/pueued\n")
        self.assertEqual(rows, {"entries": [{"pid": 7, "ppid": 1, "stat": "S", "elapsed": "01:02", "wchan": "-",
                                             "command": "pueued"}], "truncated": False})

    def test_process_rows_are_bounded(self):
        table = "".join(f"{pid} 1 S 00:01 - delegate\n" for pid in range(1, stall.PROCESS_ROW_LIMIT + 3))
        rows = stall.supervisor_processes(table)
        entries = rows["entries"]
        assert isinstance(entries, list)  # narrows the receipt value for the check below
        self.assertTrue(rows["truncated"])
        self.assertEqual([row["pid"] for row in entries], list(range(1, stall.PROCESS_ROW_LIMIT + 1)))

    def test_the_native_process_table_lists_this_process(self):
        """The host's ps accepts the format, and its rows split into the six expected fields."""
        rows = {int(line.split(None, 5)[0]): line.split(None, 5)
                for line in stall._process_table().splitlines() if line.strip()}
        self.assertIn(os.getpid(), rows)
        self.assertEqual(len(rows[os.getpid()]), 6)
        self.assertEqual(int(rows[os.getpid()][1]), os.getppid())

    def test_the_state_listing_is_bounded(self):
        with tempfile.TemporaryDirectory(prefix="stall-state-") as temporary:
            state = Path(temporary)
            for index in range(stall.STATE_ENTRY_LIMIT + 5):
                (state / f"record-{index:04d}").write_bytes(b"x")
            listing = stall.state_entries(state)
        entries = listing["entries"]
        assert isinstance(entries, list)  # narrows the receipt value for the checks below
        self.assertTrue(listing["truncated"])
        self.assertEqual(len(entries), stall.STATE_ENTRY_LIMIT)
        self.assertEqual(entries[0], {"path": "record-0000", "kind": "file", "size": 1,
                                      "age_seconds": entries[0]["age_seconds"]})

    def test_a_symlinked_state_root_is_refused_not_followed(self):
        with tempfile.TemporaryDirectory(prefix="stall-state-") as temporary:
            target = Path(temporary) / "elsewhere"
            target.mkdir()
            (target / "private-name").write_bytes(b"x")
            link = Path(temporary) / "state"
            link.symlink_to(target)
            with self.assertRaises(NotADirectoryError):
                stall.state_entries(link)

    def test_a_subdirectory_removed_during_the_walk_is_marked_vanished_once(self):
        with tempfile.TemporaryDirectory(prefix="stall-state-") as temporary:
            state = Path(temporary)
            gone = state / "gone"
            gone.mkdir()
            (state / "kept").write_bytes(b"x")
            real_walk = os.walk

            def walk_losing_a_directory(top, onerror):
                # The root is listed first; the subdirectory is removed before the walk descends into it.
                walk = real_walk(top, onerror=onerror)
                yield next(walk)
                gone.rmdir()
                yield from walk

            with mock.patch.object(stall.os, "walk", walk_losing_a_directory):
                listing = stall.state_entries(state)
        self.assertEqual(listing, {"entries": [
            {"path": "gone", "kind": "vanished"},
            {"path": "kept", "kind": "file", "size": 1, "age_seconds": mock.ANY},
        ], "truncated": False})

    def test_a_failed_observation_is_recorded_beside_the_others(self):
        timeout = subprocess.TimeoutExpired(["delegate"], 45, stderr=b"")
        with mock.patch.object(stall, "_process_table", side_effect=OSError(errno.ENOENT, "no ps")):
            snapshot = stall._stall_snapshot(timeout, "/nonexistent/state-root")
        self.assertEqual(snapshot["stacks"], {"present": False})
        self.assertEqual(snapshot["processes"], {"error": {"type": "FileNotFoundError", "message": "[Errno 2] no ps"}})
        self.assertEqual(snapshot["state_entries"], {"error": {
            "type": "FileNotFoundError", "message": "[Errno 2] No such file or directory: '/nonexistent/state-root'"}})


if __name__ == "__main__":
    unittest.main()
