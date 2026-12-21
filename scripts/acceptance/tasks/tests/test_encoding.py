"""The task wire encoding binds exact field order, escaping and validity."""

import unittest

from scripts.acceptance.testing.record_fixtures import object_at
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.tasks.specification import _canonical_task_bytes


class TaskEncodingTests(unittest.TestCase):
    def test_task_encoding_keeps_field_order_and_go_escaping(self):
        task: dict[str, object] = {
            "brief_length": 1, "brief_sha256": "c" * 64, "budget_nanos": 1,
            "requested_config": {"permission": "read-only", "model": "雪<&>\u2028\u2029"},
            "canonical_cwd": "/workspace", "mode": "read-only", "provider": "pi:json",
            "task_id": "b" * 32, "root_id": "a" * 32, "schema_version": 1,
        }
        expected = (
            b'{"schema_version":1,"root_id":"' + b"a" * 32 +
            b'","task_id":"' + b"b" * 32 +
            b'","provider":"pi:json","mode":"read-only","canonical_cwd":"/workspace",' +
            b'"requested_config":{"model":"' + '雪'.encode() +
            b'\\u003c\\u0026\\u003e\\u2028\\u2029","permission":"read-only"},' +
            b'"budget_nanos":1,"brief_sha256":"' + b"c" * 64 + b'","brief_length":1}\n')
        self.assertEqual(_canonical_task_bytes(task), expected)
        for value, cause in ((float("nan"), ValueError), (object(), TypeError),
                             ("\ud800", UnicodeEncodeError)):
            with self.subTest(value_type=type(value).__name__):
                object_at(task, "requested_config")["model"] = value
                with self.assertRaisesRegex(
                        AcceptanceFailure, "inspection task cannot be canonically encoded") as raised:
                    _canonical_task_bytes(task)
                self.assertIsInstance(raised.exception.__cause__, cause)


if __name__ == "__main__":
    unittest.main()
