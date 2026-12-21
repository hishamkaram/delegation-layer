"""Real producer ZIP format and bounded read requests."""

from pathlib import Path
import sys
import unittest
import zipfile

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_verification.candidate.inventory import PAYLOAD_MEMBER_COUNT
from scripts.release_tests.candidate.distribution import ARCHIVE_PATHS, manifest_bytes, payload_files
from scripts.release_tests.candidate.container import MIB, Member, members
from scripts.release_tests.candidate.fixtures import CandidateArtifactCase


# The loader's single-read budget, pinned by the central-directory pair below.
READ_BUDGET = 2 * MIB


def empty_entries(count: int) -> list[Member]:
    return [Member(f"n{index:05d}", b"", zipfile.ZIP_STORED) for index in range(count)]


class ProducerFormatTests(CandidateArtifactCase):
    def test_stored_deflated_comments_and_data_descriptors_load_exactly(self):
        files = payload_files()
        manifest = manifest_bytes(files)
        compression = {name: zipfile.ZIP_STORED for name in sorted(files)[::2]}
        entries = [Member(entry.name, entry.data, entry.compression, comment=b"member comment")
                   for entry in members(files, manifest, **compression)]
        served = self.serve(entries, files=files, manifest=manifest, comment=b"archive comment")
        with zipfile.ZipFile(served.container) as bundle:
            infos = bundle.infolist()
        self.assertEqual({info.compress_type for info in infos}, {zipfile.ZIP_STORED, zipfile.ZIP_DEFLATED})
        self.assertEqual({info.flag_bits & 0x08 for info in infos}, {0x08})
        loaded = self.load(served.locator)
        for name, data in files.items():
            self.assertEqual((loaded.payload / name).read_bytes(), data)

    def test_large_stored_and_compressed_members_stream_within_the_read_budget(self):
        stored = (bytes(range(256)) * (3 * MIB // 256)) + b"tail"
        files = payload_files(**{ARCHIVE_PATHS[0]: stored, ARCHIVE_PATHS[1]: bytes(8 * MIB)})
        manifest = manifest_bytes(files)
        served = self.serve(members(files, manifest, **{ARCHIVE_PATHS[0]: zipfile.ZIP_STORED}),
                            files=files, manifest=manifest)
        reads: list[int] = []
        with self.spy_reads(reads):
            loaded = self.load(served.locator)
        self.assertEqual((loaded.payload / ARCHIVE_PATHS[0]).read_bytes(), stored)
        self.assertEqual((loaded.payload / ARCHIVE_PATHS[1]).stat().st_size, 8 * MIB)
        self.assertTrue(reads)
        self.assertLessEqual(max(reads), READ_BUDGET)


class ReadBudgetTests(CandidateArtifactCase):
    def test_budget_covers_every_spec_valid_read_of_the_payload(self):
        central_directory = PAYLOAD_MEMBER_COUNT * (46 + 3 * 65535)
        self.assertGreaterEqual(READ_BUDGET, max(central_directory, 65535 + 22, MIB))

    def test_central_directory_over_budget_is_refused_before_it_is_read(self):
        served = self.serve(empty_entries(42000))
        self.assertGreater(served.container.stat().st_size, READ_BUDGET)
        reads: list[int] = []
        with self.spy_reads(reads):
            error = self.refused("candidate_zip_read_budget_exceeded", served.locator)
        self.assertEqual(error.stage, "load-candidate-artifact")
        self.assertTrue(reads)
        self.assertLessEqual(max(reads), READ_BUDGET)
        self.assertEqual(self.payload_names(), [])
        self.assertTrue((self.root / f"load-{self.loads}" / "container.zip").exists())

    def test_central_directory_within_budget_reaches_the_count_check(self):
        for count in (40000, 3000):
            with self.subTest(count=count):
                served = self.serve(empty_entries(count))
                self.refused("candidate_zip_inventory_mismatch", served.locator)
                self.assertEqual(self.payload_names(), [])


if __name__ == "__main__":
    unittest.main()
