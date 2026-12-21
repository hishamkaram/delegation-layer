"""Only bounded, unique-key UTF-8 receipts may reach native proof validation."""

from concurrent.futures import ThreadPoolExecutor
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from scripts.acceptance.descriptors import closing_owned
from scripts.acceptance.native_lifetime.contract import validate_receipt
from scripts.acceptance.native_lifetime.receipt import MAX_RECEIPT_BYTES, read_receipt
from scripts.acceptance.testing.resources import open_descriptors


class ReceiptReadTests(unittest.TestCase):
    def setUp(self) -> None:
        self.path = Path(self.enterContext(tempfile.TemporaryDirectory())) / "receipt.json"

    def test_receipt_reader_rejects_missing_and_oversized_files(self) -> None:
        value, errors = read_receipt(self.path)
        self.assertIsNone(value)
        self.assertEqual(errors, ["native lifetime receipt is missing or unreadable"])
        self.path.write_bytes(b"x" * (MAX_RECEIPT_BYTES + 1))
        value, errors = read_receipt(self.path)
        self.assertIsNone(value)
        self.assertEqual(errors, ["native lifetime receipt is empty or exceeds its byte limit"])

    def test_receipt_reader_rejects_duplicate_json_fields(self) -> None:
        self.path.write_text('{"verdict":"passed","verdict":"failed"}', encoding="utf-8")
        value, errors = read_receipt(self.path)
        self.assertIsNone(value)
        self.assertEqual(errors, ["native lifetime receipt is not valid UTF-8 JSON"])

    def test_fifo_receipt_needs_no_writer_and_is_never_accepted(self) -> None:
        os.mkfifo(self.path, 0o600)
        before = open_descriptors()
        rescued = False
        with ThreadPoolExecutor(max_workers=1) as readers:
            result = readers.submit(read_receipt, self.path)
            try:
                result.exception(timeout=2)
            except TimeoutError:
                rescued = True
            finally:
                if not result.done():
                    # Release a blocking reader before joining even on assertion failure.
                    rescued = True
                    with closing_owned(os.open(self.path, os.O_RDWR | os.O_NONBLOCK)):
                        result.exception(timeout=5)
            value, errors = result.result(timeout=0)
        self.assertIsNone(value)
        self.assertEqual(errors, ["native lifetime receipt is not a regular file"])
        self.assertEqual(open_descriptors(), before)
        self.assertTrue(self.path.is_fifo())
        self.assertFalse(rescued, "receipt read depended on a FIFO writer")

    def test_unsupported_json_never_reaches_validation(self) -> None:
        payloads = {
            "UTF-16": '{"verdict":"passed"}'.encode("utf-16"),
            "UTF-32 without BOM": '{"verdict":"passed"}'.encode("utf-32-le"),
            "malformed UTF-8": b'{"label":"\xff"}',
            "nested duplicate": b'{"inner":{"a":1,"a":2}}',
            "nonstandard constant": b'{"weight":NaN}',
        }
        for label, payload in payloads.items():
            with self.subTest(label=label):
                self.path.write_bytes(payload)
                self.assertEqual(read_receipt(self.path), (None, ["native lifetime receipt is not valid UTF-8 JSON"]))

    def test_replaced_regular_file_cannot_supply_receipt_bytes(self) -> None:
        self.path.write_bytes(b"{}")
        replacement = self.path.with_name("replacement")
        replacement.write_bytes(b'{"verdict":"passed"}')
        observe = Path.lstat

        def replace_after_observation(path):
            metadata = observe(path)
            if path == self.path:
                replacement.replace(self.path)
            return metadata

        before = open_descriptors()
        with patch.object(Path, "lstat", replace_after_observation):
            self.assertEqual(read_receipt(self.path), (None, ["native lifetime receipt changed while opening"]))
        self.assertEqual(open_descriptors(), before)
        self.assertEqual(self.path.read_bytes(), b'{"verdict":"passed"}')

    def test_deep_array_cannot_supply_a_receipt(self) -> None:
        self.path.write_bytes(b"[" * 2048 + b"]" * 2048)
        value, errors = read_receipt(self.path)
        if errors:
            self.assertEqual(errors, ["native lifetime receipt is not valid UTF-8 JSON"])
        else:
            self.assertEqual(validate_receipt(value, "linux", "amd64", ("", "", "")),
                             ["receipt must be a JSON object"])

    def test_empty_and_limit_sized_receipts_remain_distinct(self) -> None:
        self.path.write_bytes(b"")
        self.assertEqual(read_receipt(self.path), (None, ["native lifetime receipt is empty or exceeds its byte limit"]))
        self.path.write_bytes(b"{}".ljust(MAX_RECEIPT_BYTES))
        self.assertEqual(read_receipt(self.path), ({}, []))
