"""Exact candidate payload checks after publishing the manifest."""

from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_tests.candidate_build import fixtures as support
from scripts.release_tests.release_fixture import FixtureTree
from scripts.acceptance.evidence.digests import sha
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.release_verification.candidate_build import output as candidate_output
from scripts.release_verification.candidate_build.plan import STAGE
from scripts.release_verification.candidate_build.context import BuildContext
from scripts.release_verification.candidate_build.plan import BuildRequest
from scripts.release_verification.candidate_build.plan import build_inputs
from scripts.release_verification.candidate_build.plan import build_manifest
from scripts.release_verification.candidate.inventory import MANIFEST_PATH
from scripts.release_verification.candidate.inventory import ArtifactKind
from scripts.release_verification.candidate.encoding import encode_manifest
from scripts.release_verification.candidate.inventory import expected_inventory
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_tests.candidate_build.expected import PAYLOAD_NAMES


class PayloadInventoryTests(unittest.TestCase):
    """The finished payload holds exactly the canonical inventory and its manifest."""

    def setUp(self):
        self.tree = FixtureTree.open(prefix="candidate-payload-inventory", label="candidate payload inventory")
        self.addCleanup(self.tree.dispose)
        output = self.tree.root / "payload"
        output.mkdir()
        request = BuildRequest(version=support.VERSION, commit="a1" * 20, base_commit="c3" * 20,
                               repository="hishamkaram/delegation-layer")
        files = {}
        for path, _kind, _os, _arch in expected_inventory(support.VERSION):
            data = f"{path} payload bytes\n".encode()
            (output / path).write_bytes(data)
            files[path] = (len(data), sha(data))
        inputs = build_inputs(config_sha256="1" * 64,
                              go_sum_sha256="2" * 64, go="1.27.3", goreleaser="2.18.1", python="3.12.13",
                              node="22.11.0")
        self.manifest = encode_manifest(build_manifest(request, tree="b2" * 20, inputs=inputs, files=files))
        (output / MANIFEST_PATH).write_bytes(self.manifest)
        self.context = BuildContext(
            request=request, receipt={}, environment={}, clone=self.tree.root / "clone",
            work=self.tree.root / "work", output=output, owner=DirectoryOwner(),
            goreleaser=self.tree.root / "goreleaser")

    def assert_not_exact(self):
        with self.assertRaises(VerificationError) as caught:
            candidate_output._require_exact_payload(self.context, self.manifest)
        self.assertEqual((caught.exception.code, caught.exception.stage),
                         ("candidate_payload_not_exact", STAGE))

    def test_the_exact_inventory_and_manifest_are_accepted(self):
        self.assertEqual(sorted(path.name for path in self.context.output.iterdir()), PAYLOAD_NAMES)
        candidate_output._require_exact_payload(self.context, self.manifest)

    def test_an_extra_file_is_refused(self):
        (self.context.output / "stray.txt").write_bytes(b"stray\n")
        self.assert_not_exact()

    def test_a_missing_file_is_refused(self):
        archive = next(path for path, kind, _os, _arch in expected_inventory(support.VERSION)
                       if kind is ArtifactKind.ARCHIVE)
        (self.context.output / archive).unlink()
        self.assert_not_exact()


if __name__ == "__main__":
    unittest.main()
