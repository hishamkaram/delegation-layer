"""Exact source and artifact selection for each channel."""

from __future__ import annotations

from dataclasses import replace
from pathlib import Path
import sys
import unittest

repository_root = str(Path(__file__).resolve().parents[3])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.release_verification.candidate_install import admission as proof_input, witness as proof_files
from scripts.release_verification.candidate_install.channels import CHANNEL_RULES
from scripts.release_verification.candidate_install.channels import WITNESS_ROLE_KINDS
from scripts.release_verification.candidate_install.channels import InstallChannel
from scripts.release_verification.candidate.inventory import PLATFORMS
from scripts.release_verification.candidate.inventory import ArtifactKind
from scripts.release_verification.candidate.manifest import SourceIdentity
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_tests.candidate_install.checkout import INSTALL_SH, ProofCase


class ChannelFilesTests(ProofCase):
    def test_each_channel_supplies_exactly_its_consumed_roles_with_the_host_archive(self) -> None:
        payload = self.tree.root / "payload"
        platform = PLATFORMS[0]
        for channel in InstallChannel:
            with self.subTest(channel=channel):
                files = proof_files.channel_files(self.manifest, payload, channel, platform)
                consumed = CHANNEL_RULES[channel].consumed
                self.assertEqual({role for role, _ in files.roles()},
                                 {role for role, kind in WITNESS_ROLE_KINDS.items() if kind in consumed})
                self.assertEqual(files.archive, payload / self.manifest.archive(*platform).path)
        self.assertIn("package", dict(proof_files.channel_files(self.manifest, payload, InstallChannel.BREW,
                                                           ("Darwin", "arm64")).roles()))

    def test_an_unlisted_host_platform_refuses(self) -> None:
        self.assertRefused("candidate_platform_unknown", proof_files.channel_files, self.manifest,
                           self.tree.root, InstallChannel.SHELL, ("Linux", "riscv64"))

    def test_operator_channel_names_map_to_contract_channels(self) -> None:
        self.assertEqual(proof_input.CHANNELS, {"shell": InstallChannel.SHELL, "npm": InstallChannel.NPM,
                                        "homebrew": InstallChannel.BREW})


class InstallerSourceTests(ProofCase):
    def read(self, manifest=None) -> bytes:
        return self.call(proof_files.installer_source, {"commands": []}, checkout=self.checkout,
                         manifest=manifest or self.manifest)

    def test_the_source_commit_blob_wins_over_the_working_tree(self) -> None:
        (self.checkout / "install.sh").write_bytes(b"#!/bin/sh\necho substituted\n")
        self.assertEqual(self.read(), INSTALL_SH)

    def test_the_manifest_commit_selects_the_bytes_not_head(self) -> None:
        later = self.repository.commit({"install.sh": b"#!/bin/sh\necho later\n"}, "later")
        self.assertNotEqual(later, self.head)
        self.assertEqual(self.read(), INSTALL_SH)

    def test_a_committed_symlink_installer_refuses(self) -> None:
        (self.checkout / "install.sh").unlink()
        (self.checkout / "install.sh").symlink_to("scripts")
        self.repository.git("add", "--all")
        self.repository.git("commit", "--quiet", "-m", "symlink")
        commit = self.repository.git("rev-parse", "HEAD")
        manifest = replace(self.manifest, source=SourceIdentity(
            commit=commit, tree=self.repository.tree_of(commit), base_commit=commit))
        with self.assertRaises(VerificationError) as caught:
            self.read(manifest)
        self.assertEqual(caught.exception.code, "registry_file_not_regular")

    def test_a_source_commit_without_local_objects_refuses_without_fallback(self) -> None:
        manifest = replace(self.manifest, source=SourceIdentity(
            commit="1" * 40, tree=self.manifest.source.tree, base_commit="1" * 40))
        with self.assertRaises(VerificationError) as caught:
            self.read(manifest)
        self.assertNotIn(caught.exception.code, {"registry_file_missing", "registry_file_not_regular"})


class ImportClosureTests(unittest.TestCase):
    def test_artifact_kinds_of_every_channel_installer_are_consumed(self) -> None:
        for rule in CHANNEL_RULES.values():
            self.assertTrue(rule.installer_kind is None or rule.installer_kind in rule.consumed)
        self.assertIs(WITNESS_ROLE_KINDS["formula"], ArtifactKind.HOMEBREW_FORMULA)


if __name__ == "__main__":
    unittest.main()
