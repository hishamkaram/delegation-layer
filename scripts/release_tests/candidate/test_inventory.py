"""Inventory entry limits and exact workflow payload names."""

from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.acceptance.testing.record_fixtures import array_at
from scripts.acceptance.testing.record_fixtures import object_at
from scripts.release_verification.candidate.codec import encode_record
from scripts.release_verification.candidate.codec import load_record
from scripts.release_verification.candidate.locator import CANDIDATE_WORKFLOW_PATH
from scripts.release_verification.candidate.inventory import MANIFEST_PATH
from scripts.release_verification.candidate.inventory import MAX_CONTAINER_BYTES
from scripts.release_verification.candidate.encoding import MAX_MANIFEST_BYTES
from scripts.release_verification.candidate.inventory import PAYLOAD_MEMBER_COUNT
from scripts.release_verification.candidate.manifest import STAGE
from scripts.release_verification.candidate.manifest import ArtifactEntry
from scripts.release_verification.candidate.inventory import ArtifactKind
from scripts.release_verification.candidate.locator import candidate_artifact_name
from scripts.release_verification.candidate.encoding import encode_manifest
from scripts.release_verification.candidate.inventory import entry_limit
from scripts.release_verification.candidate.inventory import expected_inventory
from scripts.release_verification.candidate.encoding import parse_manifest
from scripts.release_verification.candidate.inventory import payload_paths
from scripts.release_tests.candidate.sizes import MIB, KIND_LIMITS, VERSION, sized, refused_code


REPOSITORY_ROOT = Path(__file__).resolve().parents[3]


class EntryLimitTests(unittest.TestCase):
    def test_each_kind_is_bounded_by_its_own_reader(self):
        self.assertEqual({kind: entry_limit(kind) for kind in ArtifactKind}, KIND_LIMITS)

    def test_complete_manifest_roundtrips_at_every_kind_limit(self):
        for kind, limit in KIND_LIMITS.items():
            with self.subTest(kind=kind.value):
                value = sized(kind, limit)
                self.assertEqual(parse_manifest(encode_manifest(value)), value)

    def test_one_byte_past_a_kind_limit_is_refused_by_construction_and_by_parsing(self):
        for kind, limit in KIND_LIMITS.items():
            with self.subTest(kind=kind.value):
                error = refused_code(self, sized, kind, limit + 1)
                self.assertEqual((error.code, error.stage), ("candidate_artifact_invalid", STAGE))
                record = load_record(encode_manifest(sized(kind, limit)), max_bytes=MAX_MANIFEST_BYTES,
                                     stage=STAGE)
                for item in array_at(record, "artifacts"):
                    artifact = object_at(item)
                    if artifact["kind"] == kind.value:
                        artifact["size"] = limit + 1
                error = refused_code(self, parse_manifest, encode_record(record, STAGE))
                self.assertEqual((error.code, error.stage), ("candidate_artifact_invalid", STAGE))

    def test_a_size_valid_for_the_archive_is_refused_for_every_smaller_kind(self):
        size = KIND_LIMITS[ArtifactKind.NPM_PACKAGE] + 1
        self.assertEqual(sized(ArtifactKind.ARCHIVE, size).archive("Linux", "amd64").size, size)
        for kind in (ArtifactKind.CHECKSUMS, ArtifactKind.HOMEBREW_FORMULA, ArtifactKind.NPM_PACKAGE):
            with self.subTest(kind=kind.value):
                self.assertEqual(refused_code(self, sized, kind, size).code, "candidate_artifact_invalid")

    def test_invalid_kind_or_size_keeps_the_canonical_error(self):
        template = dict(path="checksums.txt", os=None, arch=None, sha256="a" * 64)
        for kind in (None, "checksums", 0, object()):
            with self.subTest(kind=kind):
                error = refused_code(self, ArtifactEntry, kind=kind, size=1, **template)
                self.assertEqual((error.code, error.stage), ("candidate_artifact_invalid", STAGE))
        for size in (0, -1, True, 1.0, "1", None):
            with self.subTest(size=size):
                error = refused_code(self, ArtifactEntry, kind=ArtifactKind.CHECKSUMS, size=size,
                                     **template)
                self.assertEqual((error.code, error.stage), ("candidate_artifact_invalid", STAGE))

    def test_manifest_path_is_owned_by_the_inventory_beside_its_seven_files(self):
        self.assertEqual(MANIFEST_PATH, "candidate-manifest.json")
        self.assertNotIn(MANIFEST_PATH, [path for path, _kind, _os, _arch in expected_inventory(VERSION)])


class PayloadNamesTests(unittest.TestCase):
    def test_payload_is_the_flat_inventory_and_its_manifest(self):
        inventory = [path for path, _kind, _os, _arch in expected_inventory(VERSION)]
        self.assertEqual(payload_paths(VERSION), tuple(sorted([*inventory, MANIFEST_PATH])))
        self.assertTrue(all("/" not in path for path in payload_paths(VERSION)))

    def test_member_count_and_container_budget_derive_from_the_inventory(self):
        self.assertEqual(PAYLOAD_MEMBER_COUNT, len(payload_paths(VERSION)))
        self.assertEqual(PAYLOAD_MEMBER_COUNT, 8)
        self.assertEqual(MAX_CONTAINER_BYTES, PAYLOAD_MEMBER_COUNT * entry_limit(ArtifactKind.ARCHIVE))
        self.assertEqual(MAX_CONTAINER_BYTES, 2 * 1024 * MIB)
        worst_payload = sum(entry_limit(kind) for _path, kind, _os, _arch in expected_inventory(VERSION))
        self.assertGreater(MAX_CONTAINER_BYTES, worst_payload + MAX_MANIFEST_BYTES)

    def test_artifact_name_and_workflow_match_the_ci_upload(self):
        workflow = REPOSITORY_ROOT / CANDIDATE_WORKFLOW_PATH
        source = workflow.read_text()
        self.assertTrue(source.startswith("name: CI\n"))
        expression = "development-candidate-${{ github.run_id }}-${{ github.run_attempt }}"
        self.assertIn(f"          name: {expression}\n", source)
        rendered = expression.replace("${{ github.run_id }}", "901").replace("${{ github.run_attempt }}", "2")
        self.assertEqual(candidate_artifact_name(901, 2), rendered)


if __name__ == "__main__":
    unittest.main()
