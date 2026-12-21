"""Member identity, duplicate paths and partial payload failures."""

import errno
import os
from pathlib import Path
import stat
import sys
import unittest
from unittest.mock import patch
import warnings
import zipfile

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_verification.candidate import payload as candidate_payload
from scripts.acceptance.evidence.byteio import write_all
from scripts.release_verification.candidate.inventory import MANIFEST_PATH
from scripts.release_verification.candidate.inventory import payload_paths
from scripts.release_tests.candidate.distribution import ARCHIVE_PATHS, manifest_bytes, payload_files
from scripts.release_tests.candidate.container import Member, members
from scripts.release_tests.candidate.identity import VERSION
from scripts.release_tests.candidate.fixtures import CandidateArtifactCase
from scripts.release_tests.candidate.members import FORMULA, entries_with


class MemberShapeTests(CandidateArtifactCase):
    def refused_before_writes(self, code: str, entries: list[Member], files: dict[str, bytes], **options):
        served = self.serve(entries, files=files, manifest=manifest_bytes(files), **options)
        self.refused(code, served.locator)
        self.assertEqual(self.payload_names(), [])

    def test_unsafe_or_ambiguous_members_are_refused_before_any_write(self):
        data = payload_files()[FORMULA]
        variants = {
            "slash": Member("nested/" + FORMULA, data), "backslash": Member("nested\\" + FORMULA, data),
            "parent": Member("..", data), "dot": Member(".", data), "directory": Member("nested/", b""),
            "symlink": Member(FORMULA, data, external_attr=(stat.S_IFLNK | 0o777) << 16),
            "device": Member(FORMULA, data, external_attr=(stat.S_IFCHR | 0o644) << 16),
            "bzip2": Member(FORMULA, data, zipfile.ZIP_BZIP2),
            "duplicate": Member("checksums.txt", data),
        }
        for label, member in variants.items():
            with self.subTest(member=label), warnings.catch_warnings():
                warnings.simplefilter("ignore", UserWarning)
                entries, files = entries_with(FORMULA, member)
                self.refused_before_writes("candidate_zip_member_invalid", entries, files)

    def test_encryption_flags_and_changed_names_are_refused_before_any_write(self):
        def central(change):
            def apply(infos):
                change(next(info for info in infos if info.filename == FORMULA))
            return apply

        changes = {
            "encrypted": lambda info: setattr(info, "flag_bits", info.flag_bits | 0x01),
            "strong-encryption": lambda info: setattr(info, "flag_bits", info.flag_bits | 0x40),
            "nul-name": lambda info: setattr(info, "filename", FORMULA + "\x00.txt"),
        }
        files = payload_files()
        for label, change in changes.items():
            with self.subTest(change=label):
                self.refused_before_writes("candidate_zip_member_invalid",
                                           members(files, manifest_bytes(files)), files,
                                           central=central(change))

    def test_member_names_and_count_must_equal_the_manifest_inventory(self):
        files = payload_files()
        valid = members(files, manifest_bytes(files))
        renamed, _ = entries_with(FORMULA, Member("formula.rb", files[FORMULA]))
        unmanifested = [Member("other.json", entry.data) if entry.name == MANIFEST_PATH else entry
                        for entry in valid]
        for label, entries in (("missing", valid[:-1]), ("extra", [*valid, Member("extra", b"x")]),
                               ("renamed", renamed), ("no-manifest", unmanifested)):
            with self.subTest(entries=label):
                self.refused_before_writes("candidate_zip_inventory_mismatch", entries, files)

    def test_an_oversized_manifest_member_is_refused_before_it_is_bound(self):
        entries, files = entries_with(MANIFEST_PATH, Member(MANIFEST_PATH, b" " * (64 * 1024 + 1)))
        self.refused_before_writes("candidate_manifest_too_large", entries, files)


class PartialPayloadTests(CandidateArtifactCase):
    def test_changed_member_bytes_are_refused_and_written_files_are_kept(self):
        files = payload_files()
        same_size = bytes(reversed(files[FORMULA]))
        entries, _ = entries_with(FORMULA, Member(FORMULA, same_size), files)
        served = self.serve(entries, files=files, manifest=manifest_bytes(files))
        self.refused("candidate_payload_member_mismatch", served.locator)
        written = self.payload_names()
        self.assertIn(FORMULA, written)
        self.assertEqual((self.root / f"load-{self.loads}" / "payload" / FORMULA).read_bytes(), same_size)
        self.assertLess(len(written), len(payload_paths(VERSION)))

    def test_a_member_of_another_size_is_refused_without_creating_its_file(self):
        files = payload_files()
        entries, _ = entries_with(FORMULA, Member(FORMULA, files[FORMULA] + b"!"), files)
        served = self.serve(entries, files=files, manifest=manifest_bytes(files))
        self.refused("candidate_payload_member_mismatch", served.locator)
        self.assertNotIn(FORMULA, self.payload_names())
        self.assertIn(MANIFEST_PATH, self.payload_names())

    def test_crc_mismatch_keeps_the_partial_member_and_every_earlier_file(self):
        def corrupt(infos):
            info = next(info for info in infos if info.filename == ARCHIVE_PATHS[0])
            info.CRC ^= 1

        served = self.serve(central=corrupt)
        self.refused("candidate_zip_invalid", served.locator)
        written = self.payload_names()
        self.assertIn(ARCHIVE_PATHS[0], written)
        self.assertNotIn(ARCHIVE_PATHS[1], written)
        self.assertIn(MANIFEST_PATH, written)

    def test_a_payload_write_failure_keeps_its_cause_and_the_partial_file(self):
        def stalled(descriptor: int, data: bytes) -> None:
            with patch.object(os, "write", return_value=0):
                write_all(descriptor, data)

        served = self.serve()
        no_space = OSError(errno.ENOSPC, "private-disk-detail")
        for label, writer, code in (("stalled", stalled, errno.EIO), ("no space", no_space, errno.ENOSPC)):
            with self.subTest(fault=label):
                with patch.object(candidate_payload, "write_all", side_effect=writer):
                    error = self.refused("candidate_payload_write_failed", served.locator)
                self.assertEqual(error.stage, "load-candidate-artifact")
                self.assertIs(type(error.__cause__), OSError)
                assert isinstance(error.__cause__, OSError)
                self.assertEqual(error.__cause__.errno, code)
                self.assertEqual(self.payload_names(), [MANIFEST_PATH])
                self.assertEqual((self.root / f"load-{self.loads}" / "payload" / MANIFEST_PATH).stat().st_size, 0)
                self.assertTrue((self.root / f"load-{self.loads}" / "container.zip").is_file())

    def test_truncated_or_foreign_containers_keep_their_owning_errors(self):
        served = self.serve()
        data = served.container.read_bytes()
        truncated = self.replace_container(served, data[:-30])
        self.refused("candidate_zip_invalid", truncated.locator)
        self.assertEqual(self.payload_names(), [])
        foreign = self.replace_container(truncated, b"<html>not an archive</html>")
        self.refused("github_artifact_header_invalid", foreign.locator)
        self.assertEqual(self.payload_names(), [])


if __name__ == "__main__":
    unittest.main()
