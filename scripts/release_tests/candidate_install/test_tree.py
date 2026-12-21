"""Candidate source tree entries and refusals."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

repository_root = str(Path(__file__).resolve().parents[3])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence.source import TreeEntry
from scripts.acceptance.evidence.source import tree_entries
from scripts.acceptance.evidence.source import VerificationError


class TreeEntryTests(unittest.TestCase):
    def assertCode(self, code, function, *args):
        with self.assertRaises(VerificationError) as caught:
            function(*args)
        self.assertEqual(caught.exception.code, code)

    def test_entries_decode_exact_paths_and_modes(self):
        oid = "a" * 40
        output = (f"100644 blob {oid}\t{"file.json"}\x00100755 blob {oid}\tbin/tool\0"
                  f"120000 blob {oid}\tlink.json\x00040000 tree {oid}\tdir\x00160000 commit {oid}\tmodule\0"
                  f"100644 blob {oid}\tname\nwith newline\0").encode()
        entries = tree_entries(output)
        self.assertEqual(entries["file.json"], TreeEntry(mode="100644", kind="blob", object_id=oid))
        self.assertEqual({path for path, entry in entries.items() if entry.regular_blob},
                         {"file.json", "bin/tool", "name\nwith newline"})
        self.assertEqual(tree_entries(b""), {})

    def test_malformed_listing_is_refused(self):
        oid = "a" * 40
        for output, code in ((f"100644 blob {oid}\ta".encode(), "git_output_invalid"),
                             (f"100644 blob {oid}\ta\x00100644 blob {oid}\ta\0".encode(), "git_output_invalid"),
                             (f"100644 blob {oid[:39]}\ta\0".encode(), "git_output_invalid"),
                             (f"10064 blob {oid}\ta\0".encode(), "git_output_invalid"),
                             (f"100644 blob {oid}\tbad".encode() + b"\xff\0", "source_path_not_utf8")):
            with self.subTest(output=output):
                self.assertCode(code, tree_entries, output)


if __name__ == "__main__":
    unittest.main()
