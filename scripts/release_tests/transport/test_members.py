"""Require the exact ZIP inventory and preserve refusal identity."""

from __future__ import annotations

import io
from pathlib import Path
import sys
import unittest
import zipfile

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_verification.transport import actions, members as zip_inventory, refusal
from scripts.acceptance.evidence.source import VerificationError


def plain_zip(members: dict[str, bytes], *, mode: int = 0o100644,
              compression: int = zipfile.ZIP_DEFLATED) -> bytes:
    buffer = io.BytesIO()
    with zipfile.ZipFile(buffer, "w") as bundle:
        for name, data in members.items():
            info = zipfile.ZipInfo(name, date_time=(2026, 10, 23, 0, 0, 0))
            info.external_attr = mode << 16
            info.compress_type = compression
            bundle.writestr(info, data)
    return buffer.getvalue()


class ZipTests(unittest.TestCase):
    LIMITS = {"receipt.json": 64, "other.json": 8}
    MEMBERS = {"receipt.json": b'{"ok": true}', "other.json": b"{}"}

    def assertRefused(self, data: bytes, code: str, limits: dict[str, int] | None = None) -> VerificationError:
        with self.assertRaises(VerificationError) as caught:
            zip_inventory.read_exact_zip(data, self.LIMITS if limits is None else limits)
        self.assertEqual((caught.exception.code, caught.exception.stage), (code, refusal.STAGE))
        return caught.exception

    def test_exactly_the_named_plain_members_are_returned_for_both_compressions(self):
        for compression in (zipfile.ZIP_STORED, zipfile.ZIP_DEFLATED):
            with self.subTest(compression=compression):
                data = plain_zip(self.MEMBERS, compression=compression)
                self.assertEqual(zip_inventory.read_exact_zip(data, self.LIMITS), self.MEMBERS)
        single = plain_zip({"receipt.json": b"{}"}, mode=0)
        self.assertEqual(zip_inventory.read_exact_zip(single, {"receipt.json": 2}), {"receipt.json": b"{}"})

    def test_the_inventory_must_equal_the_callers_names(self):
        for members in ({"receipt.json": b"{}"}, {**self.MEMBERS, "extra.json": b"{}"},
                        {"out/receipt.json": b"{}", "other.json": b"{}"},
                        {"receipt.json/": b"", "other.json": b"{}"}):
            with self.subTest(members=sorted(members)):
                self.assertRefused(plain_zip(members), zip_inventory.ZIP_INVENTORY_MISMATCH)

    def test_links_directories_unsupported_methods_and_encryption_refuse(self):
        for options in ({"mode": 0o120777}, {"mode": 0o040755}, {"compression": zipfile.ZIP_BZIP2}):
            with self.subTest(options=options):
                self.assertRefused(plain_zip(self.MEMBERS, **options), zip_inventory.ZIP_MEMBER_INVALID)
        data = bytearray(plain_zip(self.MEMBERS, compression=zipfile.ZIP_STORED))
        data[data.index(b"PK\x01\x02") + 8] |= 0x01  # the central directory's general-purpose flags
        self.assertRefused(bytes(data), zip_inventory.ZIP_MEMBER_INVALID)

    def test_each_member_is_bounded_by_its_own_limit(self):
        self.assertRefused(plain_zip({**self.MEMBERS, "other.json": b"0" * 9}), zip_inventory.ZIP_MEMBER_TOO_LARGE)
        self.assertEqual(zip_inventory.read_exact_zip(plain_zip({**self.MEMBERS, "other.json": b"0" * 8}),
                                                  self.LIMITS)["other.json"], b"0" * 8)

    def test_corrupt_or_foreign_bytes_refuse_with_their_cause(self):
        stored = plain_zip(self.MEMBERS, compression=zipfile.ZIP_STORED)
        corrupt = stored.replace(self.MEMBERS["receipt.json"], b"X" * len(self.MEMBERS["receipt.json"]), 1)
        error = self.assertRefused(corrupt, zip_inventory.ZIP_INVALID)
        self.assertIsInstance(error.__cause__, zipfile.BadZipFile)
        self.assertIsInstance(self.assertRefused(b"PK\x03\x04 not a zip", zip_inventory.ZIP_INVALID).__cause__,
                              zipfile.BadZipFile)

    def test_only_this_modules_refusals_are_translated(self):
        codes = {zip_inventory.ZIP_INVALID: "caller_zip_invalid"}
        self.assertEqual(refusal.refusal_code(VerificationError(zip_inventory.ZIP_INVALID, refusal.STAGE), codes),
                         "caller_zip_invalid")
        self.assertIsNone(refusal.refusal_code(VerificationError(zip_inventory.ZIP_INVALID, "other"), codes))
        self.assertIsNone(refusal.refusal_code(VerificationError(actions.LISTING_INVALID, refusal.STAGE),
                                                 codes))


if __name__ == "__main__":
    unittest.main()
