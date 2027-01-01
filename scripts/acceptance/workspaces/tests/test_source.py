"""The source manifest lists every file that one receipt can hold, and no more."""

from __future__ import annotations

import unittest
from unittest import mock

from scripts.acceptance.workspaces.scenarios import evidence
from scripts.acceptance.workspaces.scenarios import source
from scripts.acceptance.workspaces.scenarios.context import WorkspaceContext
from scripts.acceptance.workspaces.scenarios.model import MAX_COMPACT_ITEMS


class SourceEntryBoundTests(unittest.TestCase):
    def _paths(self, count: int) -> list[str]:
        listed = b"".join(b"file-%d\x00" % index for index in range(count))
        with mock.patch.object(source, "_git_ok", return_value=listed):
            return source._git_input_paths(mock.Mock(spec=WorkspaceContext))

    def test_the_largest_listed_repository_fits_a_receipt(self):
        paths = self._paths(MAX_COMPACT_ITEMS)
        self.assertEqual(len(paths), MAX_COMPACT_ITEMS)
        self.assertEqual(evidence._compact(paths), paths)

    def test_a_repository_that_no_receipt_can_hold_is_refused_by_name(self):
        with self.assertRaisesRegex(RuntimeError, "source manifest exceeds entry bound"):
            self._paths(MAX_COMPACT_ITEMS + 1)


if __name__ == "__main__":
    unittest.main()
