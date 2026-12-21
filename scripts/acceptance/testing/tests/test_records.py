"""Checked access to nested mutable record fixtures."""

from __future__ import annotations
import unittest
from scripts.acceptance.testing.record_fixtures import array_at
from scripts.acceptance.testing.record_fixtures import object_at


class RecordFixtureTraversalTests(unittest.TestCase):
    def test_traversal_returns_original_containers_for_mutation(self):
        record: dict[str, object] = {"value": 1}
        items = [record]
        root = {"items": items}
        self.assertIs(array_at(root, "items"), items)
        self.assertIs(object_at(root, "items", -1), record)
        object_at(root, "items", 0)["value"] = "changed"
        self.assertEqual(record["value"], "changed")

    def test_malformed_fixture_paths_are_explicit_failures(self):
        for root, path in (({}, ("missing",)), ({"items": []}, ("items", 0)),
                           ({"items": [{}]}, ("items", True)), ([], ("field",)),
                           ({1: {}}, ("field",)), ({"items": 1}, ("items", 0))):
            with self.subTest(root=root, path=path), self.assertRaises(AssertionError):
                object_at(root, *path)
        with self.assertRaises(AssertionError):
            array_at({"items": {}}, "items")
        with self.assertRaises(AssertionError):
            object_at({"items": []}, "items")


if __name__ == "__main__":
    unittest.main()
