"""Observe allowed and denied installer downloads through the isolated shim."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

repository_root = str(Path(__file__).resolve().parents[3])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.release_tests.candidate_install import fixtures as support
from scripts.release_tests.candidate_install import recording
from scripts.release_tests.release_fixture import FixtureTree
from scripts.release_verification.candidate_install import downloads as download_rules
from scripts.release_verification.candidate_install.shim import prepare_shim
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.receipt import new_receipt
from scripts.release_tests.candidate_install.urls import ARCHIVE, CHECKSUMS


class ShimTests(unittest.TestCase):
    def setUp(self):
        self.tree = FixtureTree.open(prefix=support.TREE_PREFIX, label=support.TREE_LABEL)
        self.addCleanup(self.tree.dispose)
        self.recording = recording.RecordingPorts(self.tree)
        self.root = self.tree.root
        self.served = self.root / "served.bin"
        self.served.write_bytes(b"candidate bytes")
        self.shim = prepare_shim(self.root, {ARCHIVE: self.served})
        self.receipt = new_receipt("shim", "v1.2.3", "a" * 40)

    def curl(self, *args: str) -> None:
        env = {"PATH": "/usr/bin:/bin", **self.shim.environment()}
        self.recording.run(
            self.receipt, "shim", [str(self.shim.directory / "curl"), *args], env, cwd=self.root)

    def assertDenied(self, *args: str):
        with self.assertRaises(VerificationError) as caught:
            self.curl(*args)
        self.assertEqual(caught.exception.code, "command_failed")
        self.assertEqual(self.receipt["commands"][-1]["exit_code"], 22)
        self.assertFalse((self.root / "out").exists())
        self.assertEqual(self.shim.requests()[-1].outcome, "denied")

    def test_answers_the_exact_url_with_the_exact_file_and_records_it(self):
        options = ["-fsSL", "--connect-timeout", "5", "--retry", "2"]
        self.curl(*options, "-o", str(self.root / "out"), ARCHIVE)
        self.assertEqual((self.root / "out").read_bytes(), b"candidate bytes")
        self.assertEqual(self.shim.requests(), (download_rules.RequestRecord("served", ARCHIVE),))

    def test_refuses_unknown_urls_lookups_redirect_options_and_extra_urls(self):
        out = str(self.root / "out")
        self.assertDenied("-fsSL", "-o", out, ARCHIVE + "x")
        self.assertDenied("-fsSL", "-o", "/dev/null", "-w", "%{url_effective}", "https://github.com/o/r/releases/latest")
        self.assertDenied("-fsSL", "--location", "-o", out, ARCHIVE)
        self.assertDenied("-fsSL", "-o", out, ARCHIVE, CHECKSUMS)
        self.assertDenied("-fsSL", ARCHIVE)
        self.assertDenied("-fsSL", "-o", out, "https://api.github.com/repos/o/r/releases/latest")
        self.assertEqual({record.outcome for record in self.shim.requests()}, {"denied"})

    def test_prepared_files_are_private_and_not_reusable(self):
        def mode(path):
            return path.stat().st_mode & 0o777

        self.assertEqual(mode(self.shim.directory / "curl"), 0o700)
        self.assertEqual(mode(self.shim.map_path), 0o600)
        self.assertEqual(mode(self.shim.log_path), 0o600)
        with self.assertRaises(FileExistsError):
            prepare_shim(self.root, {})


if __name__ == "__main__":
    unittest.main()
