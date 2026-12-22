"""Offline npm install and bootstrap using a packed checkout."""

from __future__ import annotations

from dataclasses import replace
from pathlib import Path
import json
import shutil
import sys
import unittest
from unittest.mock import patch

repository_root = str(Path(__file__).resolve().parents[3])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.release_tests.candidate_install import fixtures as support
from scripts.release_tests.candidate_install import distribution, recording
from scripts.release_verification.candidate_install import install as candidate_install
from scripts.release_tests.candidate_install import accepted as fx
from scripts.release_verification.candidate_install.channels import CHANNEL_NPM
from scripts.release_verification.published import registry
from scripts.acceptance.evidence.source import VerificationError


@unittest.skipUnless(shutil.which("npm") and shutil.which("node"), "npm and node are required for the npm candidate channel")
class NpmInstallTests(support.PackedCandidateCase):
    def test_exact_tgz_installs_binaries_and_skill_through_the_shell_installer(self):
        facts = self.verify(self.request(), channels=candidate_install.CHANNELS)
        shell, npm = facts.installs
        self.assertEqual(shell.skill_files, 0)
        self.assertEqual(npm.skill_files, len(distribution.checkout_skill_digests()))
        self.assertNotEqual(shell.binaries, npm.binaries)
        self.assertEqual(set(shell.binaries.as_mapping()), set(npm.binaries.as_mapping()))
        for item in facts.installs:
            self.assertEqual(len(item.requests), 2)
            self.assertEqual({r.outcome for r in item.requests}, {"served"})
        npm_calls = [call for call in self.recording.calls if call.name.startswith("candidate-npm-")]
        self.assertEqual([call.name for call in npm_calls], ["candidate-npm-install-cli", "candidate-npm-skill"])
        for call in npm_calls:
            assert call.cwd is not None
            self.assertIn(f"--package={self.package}", call.argv)
            self.assertEqual(call.env["npm_config_offline"], "true")
            self.assertEqual(Path(call.env["npm_config_userconfig"]).stat().st_size, 0)
            self.assertNotIn(recording.SECRET, json.dumps(call.env))
            self.assertTrue(call.cwd.is_relative_to(self.layout.root))
            self.assertFalse(call.cwd.is_relative_to(distribution.REPO_ROOT))
        self.finish_workspace()

    def test_each_archive_channel_probes_its_own_installed_directory(self):
        self.verify(self.request(), channels=candidate_install.CHANNELS)
        bins = [self.layout.root / name / "bin" for name in candidate_install.CHANNELS]
        self.assertEqual([(target.command_directory, target.supervisor_directory) for target in self.probe.targets],
                         [(path, (path / ".delegate-current").resolve(strict=True)) for path in bins])
        self.finish_workspace()

    def test_install_needs_no_registry(self):
        with patch.object(registry, "NPM_REGISTRY", "http://127.0.0.1:9/"):
            facts = self.verify(self.request(), channels=(CHANNEL_NPM,))
        self.assertEqual([item.channel for item in facts.installs], [CHANNEL_NPM])
        self.finish_workspace()

    def test_packaged_installer_refuses_a_bad_checksum_through_npm(self):
        with self.assertRaises(VerificationError) as caught:
            self.verify(self.request(checksum="0" * 64), channels=(CHANNEL_NPM,))
        self.assertEqual(caught.exception.code, "command_failed")
        self.assertEqual(len((self.layout.root / "npm" / "shim-requests.log").read_text().splitlines()), 2)
        self.assertFalse((self.layout.root / "npm" / "bin" / "delegate").exists())

    def test_packaged_skill_not_matching_expected_hashes_runs_no_child(self):
        wrong = {**distribution.checkout_skill_digests(), "SKILL.md": "0" * 64}
        with self.assertRaises(VerificationError) as caught:
            self.verify(self.request(skill=wrong), channels=(CHANNEL_NPM,))
        self.assertEqual(caught.exception.code, "npm_pack_skill_mismatch")
        self.assertEqual(self.recording.calls, [])

    def test_wrong_selected_installation_is_refused_for_the_npm_install(self):
        self.probe = recording.RecordingProbe(lambda target: fx.bootstrap(replace(
            target.binaries, delegate=self.root / "foreign" / "delegate")))
        with self.assertRaises(VerificationError) as caught:
            self.verify(self.request(), channels=(CHANNEL_NPM,))
        self.assertEqual(caught.exception.code, "install_bootstrap_mismatch")

    def test_missing_npm_is_explicit(self):
        self.recording.missing = frozenset({"npm"})
        with self.assertRaises(VerificationError) as caught:
            self.verify(self.request(), channels=(CHANNEL_NPM,))
        self.assertEqual(caught.exception.code, "npm_unavailable")


if __name__ == "__main__":
    unittest.main()
