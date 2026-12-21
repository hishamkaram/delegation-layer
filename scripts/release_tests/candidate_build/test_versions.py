"""Native version output and pin decisions."""

from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_verification.candidate_build import versions
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_tests.candidate_build.examples import refused


GORELEASER_BANNER = (b"  ____       ____      _\n |  _ \\ ___| | ___  __ _ ___  ___ _ __\n"
                     b"GitVersion:    2.18.1\nGitCommit:     deadbeef\nBuiltBy:       goreleaser\n")


class ToolOutputTests(unittest.TestCase):
    def test_version_formats_on_linux_and_macos(self):
        for system in ("linux/amd64", "darwin/arm64", "linux/arm64"):
            self.assertEqual(versions.parse_go_version(f"go version go1.27.3 {system}\n".encode()), "1.27.3")
        self.assertEqual(versions.parse_node_version(b"v22.11.0\n"), "22.11.0")
        self.assertEqual(versions.parse_python_version(b"Python 3.12.13\n"), "3.12.13")
        self.assertEqual(versions.parse_goreleaser_version(GORELEASER_BANNER), "2.18.1")
        self.assertEqual(versions.parse_goreleaser_version(GORELEASER_BANNER.replace(b"2.18.1", b"v2.18.1")),
                         "2.18.1")

    def test_malformed_version_output_is_refused(self):
        refused(self, "go_version_output_invalid", versions.parse_go_version, b"go version go1.27 linux/amd64\n")
        refused(self, "go_version_output_invalid", versions.parse_go_version,
                b"go version devel +abc linux/amd64\n")
        refused(self, "go_version_output_invalid", versions.parse_go_version,
                b"go version go1.27.3 linux/amd64\nextra\n")
        refused(self, "node_version_output_invalid", versions.parse_node_version, b"22.11.0\n")
        refused(self, "python_version_output_invalid", versions.parse_python_version, b"Python 3.12\n")
        refused(self, "goreleaser_version_output_invalid", versions.parse_goreleaser_version, b"2.18.1\n")
        refused(self, "goreleaser_version_output_invalid", versions.parse_goreleaser_version,
                GORELEASER_BANNER + b"GitVersion:    2.18.2\n")

    def test_go_pin_is_one_stable_line(self):
        self.assertEqual(versions.parse_go_pin(b"1.27.3\n"), "1.27.3")
        for data in (b"1.27.3", b"1.27.3\n\n", b"1.27.3\r\n", b"1.27\n", b"go1.27.3\n", b"1.27.3\nx\n", b""):
            with self.subTest(data=data):
                with self.assertRaises(VerificationError):
                    versions.parse_go_pin(data)

    def test_observed_go_must_equal_the_pin(self):
        versions.require_pinned_go("1.27.3", "1.27.3")
        refused(self, "go_toolchain_pin_mismatch", versions.require_pinned_go, "1.25.8", "1.27.3")


if __name__ == "__main__":
    unittest.main()
