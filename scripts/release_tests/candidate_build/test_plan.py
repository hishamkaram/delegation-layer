"""Manifest assembly from recorded files and tool identities."""

from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.acceptance.evidence.digests import sha
from scripts.release_verification.candidate_build import plan
from scripts.release_verification.candidate.inventory import ArtifactKind
from scripts.release_verification.candidate.encoding import encode_manifest
from scripts.release_verification.candidate.inventory import expected_inventory
from scripts.release_verification.candidate.encoding import parse_manifest
from scripts.release_tests.candidate_build.examples import COMMIT, BASE, REQUEST, refused


TREE = "b2" * 20


def inputs():
    return plan.build_inputs(config_sha256="1" * 64, go_sum_sha256="2" * 64,
                             go="1.27.3", goreleaser="2.18.1", python="3.12.13", node="22.11.0")


def files(version="0.1.37"):
    return {path: (100 + index, sha(path.encode()))
            for index, (path, _kind, _os, _arch) in enumerate(expected_inventory(version))}


class ManifestTests(unittest.TestCase):
    def test_manifest_binds_request_tree_inputs_and_exact_inventory(self):
        manifest = plan.build_manifest(REQUEST, tree=TREE, inputs=inputs(), files=files())
        self.assertEqual((manifest.version, manifest.build_tag), ("0.1.37", "v0.1.37"))
        self.assertEqual((manifest.source.commit, manifest.source.tree, manifest.source.base_commit),
                         (COMMIT, TREE, BASE))
        self.assertEqual(manifest.build.toolchains.go, "1.27.3")
        self.assertEqual([entry.kind for entry in manifest.artifacts].count(ArtifactKind.ARCHIVE), 4)
        self.assertEqual(parse_manifest(encode_manifest(manifest)), manifest)

    def test_missing_extra_or_zero_length_files_are_refused(self):
        missing = files()
        missing.pop("checksums.txt")
        refused(self, "candidate_files_mismatch", plan.build_manifest, REQUEST, tree=TREE,
                inputs=inputs(), files=missing)
        refused(self, "candidate_files_mismatch", plan.build_manifest, REQUEST, tree=TREE,
                inputs=inputs(), files={**files(), "extra.txt": (1, "e" * 64)})
        refused(self, "candidate_artifact_invalid", plan.build_manifest, REQUEST, tree=TREE,
                inputs=inputs(), files={**files(), "checksums.txt": (0, "e" * 64)})

    def test_wrong_version_inventory_is_refused(self):
        refused(self, "candidate_files_mismatch", plan.build_manifest, REQUEST, tree=TREE,
                inputs=inputs(), files=files("0.1.36"))


if __name__ == "__main__":
    unittest.main()
