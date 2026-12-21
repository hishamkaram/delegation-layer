"""Integrate the Brew channel with candidate installation."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest
from unittest import mock

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence.digests import sha
from scripts.release_verification.candidate_install import install as install
from scripts.release_verification.candidate_install.facts import CandidateInstallFacts
from scripts.release_verification.installation import BINARIES
from scripts.release_verification.defaults import EXPECTED_DEFAULT_STATE
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_tests.candidate_install.brew.fixture import VERSION, UNSUPPORTED, FORMULA, BrewCase


class ComposerTest(BrewCase):
    def test_default_channels_stay_shell_and_npm_and_brew_is_explicit(self):
        self.assertEqual(install.CHANNELS, ("shell", "npm"))
        self.assertIn("brew", install.SUPPORTED_CHANNELS)

    def compose(self, info: dict[str, str]) -> CandidateInstallFacts:
        return install.verify_candidate_install(
            self.request(), ports=self.recording.ports(), probe=self.probe, receipt=self.receipt,
            layout=self.layout, info=info, channels=("brew",))

    def test_brew_composes_on_the_supported_host_os_with_exact_formula_archive_binaries_and_test(self):
        actual = install.platform_identity()
        facts = self.compose(actual)
        self.assertEqual(facts.platform, (actual["os"], actual["arch"]))
        self.assertEqual(dict(facts.candidate_files),
                         {"archive": sha(self.archive.read_bytes()), "formula": sha(FORMULA)})
        (observation,) = facts.installs
        self.assertEqual((observation.channel, observation.installer_sha256), ("brew", sha(FORMULA)))
        self.assertEqual(observation.binaries.as_mapping(), {name: (self.keg / ("libexec" if name in {"pueue", "pueued"} else "bin") / name).resolve() for name in BINARIES})
        self.assertEqual((observation.delegate_version, observation.default_state), (VERSION, EXPECTED_DEFAULT_STATE))
        self.assertEqual((self.tap_dir / "Formula" / "delegation-layer.rb").read_bytes(), FORMULA)
        cache = self.receipt["candidate_brew"]["cache"]
        self.assertEqual((Path(cache["path"]).read_bytes(), cache["state"]),
                         (self.archive.read_bytes(), "absent-seeded"))
        self.assertEqual(self.receipt["candidate_brew"]["prefix"], str(self.prefix))
        self.assertEqual(self.recording.names()[-1], "candidate-brew-test")

    def test_an_unsupported_host_os_is_refused_before_any_child(self):
        with mock.patch.object(install, "platform_identity", return_value=dict(UNSUPPORTED)):
            with self.assertRaises(VerificationError) as caught:
                self.compose(UNSUPPORTED)
        self.assertEqual((caught.exception.code, caught.exception.stage),
                         ("homebrew_host_unsupported", "homebrew-observe"))
        self.assertEqual(self.recording.calls, [])

    def test_a_host_other_than_the_expected_platform_is_refused_before_any_child(self):
        actual = install.platform_identity()
        expected = dict(actual, os="Darwin" if actual["os"] == "Linux" else "Linux")
        with self.assertRaises(VerificationError) as caught:
            self.compose(expected)
        self.assertEqual(caught.exception.code, "candidate_platform_mismatch")
        self.assertEqual(self.recording.calls, [])


if __name__ == "__main__":
    unittest.main()
