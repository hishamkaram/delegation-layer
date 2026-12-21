"""Decode raw Git records without dropping unfamiliar paths."""

import os
import unittest

from scripts.change_scope.changes import ScopeError, parse_changes
from scripts.change_scope.selection import requires_full


class RawChangesTests(unittest.TestCase):
    def test_nul_records_preserve_newlines_spaces_and_non_utf8_paths(self):
        header = b":100644 100644 " + b"a" * 40 + b" " + b"b" * 40 + b" M\0"
        paths = (b"docs/with spaces.md", b"docs/with\nnewline.md", b"docs/invalid-\xff.md")
        changes = parse_changes(b"".join(header + path + b"\0" for path in paths))
        self.assertEqual(tuple(os.fsencode(change.path) for change in changes), paths)
        self.assertFalse(requires_full(changes))

    def test_truncated_and_malformed_diff_records_refuse(self):
        header = b":100644 100644 " + b"a" * 40 + b" " + b"b" * 40 + b" M\0"
        for raw in (b"unexpected\0README.md\0", header, header + b"README.md", header + b"\0"):
            with self.subTest(raw=raw):
                with self.assertRaises(ScopeError):
                    parse_changes(raw)
