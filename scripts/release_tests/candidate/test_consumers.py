"""Byte limits through actual candidate-build and install consumers."""

from pathlib import Path
import sys
import unittest
from unittest.mock import Mock

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_tests.release_fixture import FixtureTree
from scripts.acceptance.testing.resources import open_descriptors
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.release_verification.candidate_build.context import BuildContext
from scripts.release_verification.candidate_build.output import observed_files
from scripts.release_verification.candidate_build.plan import BuildRequest
from scripts.release_verification.candidate_install.channels import CHANNEL_SHELL
from scripts.release_verification.candidate_install.install import verify_candidate_install
from scripts.release_verification.candidate_install.contract import CandidateFiles
from scripts.release_verification.candidate_install.contract import CandidateInstallRequest
from scripts.release_verification.candidate.inventory import ArtifactKind
from scripts.release_verification.candidate.inventory import entry_limit
from scripts.release_verification.candidate.inventory import expected_inventory
from scripts.release_verification.contract import MAX_ARCHIVE
from scripts.release_verification.published.package import read_package_bytes
from scripts.release_tests.candidate.sizes import MIB, VERSION, sized, sparse, refused_code


class ConsumerBoundaryTests(unittest.TestCase):
    """The admission limit and the real consumer's refusal agree at the same byte."""

    def setUp(self):
        self.descriptors = open_descriptors()
        self.addCleanup(lambda: self.assertEqual(open_descriptors(), self.descriptors))
        self.tree = FixtureTree.open(prefix="candidate-limits-test", label="candidate limits fixture")
        self.addCleanup(self.tree.dispose)
        self.root = self.tree.root

    def output_directory(self) -> Path:
        output = self.root / "output"
        output.mkdir()
        for index, (path, _kind, _os, _arch) in enumerate(expected_inventory(VERSION)):
            (output / path).write_bytes(b"file %d\n" % index)
        return output

    def build_context(self, output: Path) -> BuildContext:
        return BuildContext(
            request=BuildRequest(version=VERSION, commit="a" * 40, base_commit="c" * 40,
                                 repository="hishamkaram/delegation-layer"),
            receipt={}, environment={}, clone=self.root / "clone", work=self.root / "work",
            output=output, owner=DirectoryOwner(), goreleaser=self.root / "goreleaser")

    def install_request(self, **files: Path) -> CandidateInstallRequest:
        archive = files.pop("archive", None) or self.root / "archive.tar.gz"
        installer = self.root / "install.sh"
        return CandidateInstallRequest(
            tag="v" + VERSION, repo="hishamkaram/delegation-layer", installer=installer,
            files=CandidateFiles(archive=archive, **files), skill=())

    def test_package_reader_refuses_the_first_byte_the_manifest_refuses(self):
        at_limit = sparse(self.root / "at-limit.tgz", entry_limit(ArtifactKind.NPM_PACKAGE))
        past_limit = sparse(self.root / "past-limit.tgz", entry_limit(ArtifactKind.NPM_PACKAGE) + 1)
        self.assertEqual(len(read_package_bytes(at_limit)), 16 * MIB)
        self.assertIsNotNone(sized(ArtifactKind.NPM_PACKAGE, at_limit.stat().st_size))
        error = refused_code(self, read_package_bytes, past_limit)
        self.assertEqual((error.code, error.stage), ("npm_pack_too_large", "bounded-read"))
        self.assertEqual(refused_code(self, sized, ArtifactKind.NPM_PACKAGE,
                                      past_limit.stat().st_size).code, "candidate_artifact_invalid")

    def test_builder_observes_every_kind_up_to_its_limit_and_refuses_past_it(self):
        output = self.output_directory()
        context = self.build_context(output)
        files = observed_files(context)
        self.assertEqual(sorted(files), sorted(path for path, _kind, _os, _arch in expected_inventory(VERSION)))
        for path, kind in ((output / "checksums.txt", ArtifactKind.CHECKSUMS),
                           (output / "delegation-layer.rb", ArtifactKind.HOMEBREW_FORMULA),
                           (output / f"delegation-layer-{VERSION}.tgz", ArtifactKind.NPM_PACKAGE)):
            with self.subTest(kind=kind.value):
                path.unlink()
                sparse(path, entry_limit(kind))
                self.assertEqual(observed_files(context)[path.name][0], entry_limit(kind))
                path.unlink()
                sparse(path, entry_limit(kind) + 1)
                error = refused_code(self, observed_files, context)
                self.assertEqual((error.code, error.stage), ("candidate_output_unreadable", "bounded-read"))
                path.unlink()
                path.write_bytes(b"restored\n")

    def test_builder_still_admits_an_archive_up_to_the_archive_limit(self):
        output = self.output_directory()
        archive = output / next(path for path, kind, _os, _arch in expected_inventory(VERSION)
                                if kind is ArtifactKind.ARCHIVE)
        archive.unlink()
        sparse(archive, MAX_ARCHIVE)
        self.assertEqual(observed_files(self.build_context(output))[archive.name][0], MAX_ARCHIVE)
        archive.unlink()
        sparse(archive, MAX_ARCHIVE + 1)
        error = refused_code(self, observed_files, self.build_context(output))
        self.assertEqual((error.code, error.stage), ("candidate_output_unreadable", "bounded-read"))

    def test_installer_refuses_a_candidate_file_past_its_kind_limit_before_any_effect(self):
        archive = sparse(self.root / "archive.tar.gz", 1)
        sparse(self.root / "install.sh", 1)
        for role, kind in (("package", ArtifactKind.NPM_PACKAGE), ("checksums", ArtifactKind.CHECKSUMS),
                           ("formula", ArtifactKind.HOMEBREW_FORMULA)):
            with self.subTest(role=role):
                path = sparse(self.root / f"{role}.bin", entry_limit(kind) + 1)
                request = self.install_request(archive=archive, **{role: path})
                ports = Mock()
                probe = Mock(side_effect=AssertionError("bootstrap must not run"))
                error = refused_code(self, verify_candidate_install, request, ports=ports, probe=probe,
                                     receipt={}, layout=Mock(), info={}, channels=(CHANNEL_SHELL,))
                self.assertEqual((error.code, error.stage), ("candidate_file_invalid", "bounded-read"))
                probe.assert_not_called()
                self.assertEqual(ports.mock_calls, [])


if __name__ == "__main__":
    unittest.main()
