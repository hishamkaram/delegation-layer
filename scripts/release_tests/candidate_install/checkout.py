"""Owned Git checkout and proof input fixtures."""

from __future__ import annotations

from dataclasses import replace
import json
from pathlib import Path
import unittest

from scripts.acceptance.evidence import source as source_evidence
from scripts.release_tests.candidate_install.distribution import REPO_ROOT
from scripts.release_tests.candidate import examples as fx
from scripts.release_tests.release_fixture import FixtureTree
from scripts.release_verification.candidate_install import proof as app
from scripts.release_verification.candidate_install import admission as proof_input
from scripts.release_verification.candidate_install.channels import InstallChannel
from scripts.release_verification.candidate.manifest import SourceIdentity
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_tests.candidate.identity import ARTIFACT_ID
from scripts.release_tests.candidate_install.children import observed_children
from scripts.release_tests.source_fixtures import SourceRepository


INSTALL_SH = b"#!/bin/sh\necho committed installer\n"


HARNESS_FILES = {
    source_evidence.PARSER_SOURCE: (REPO_ROOT / source_evidence.PARSER_SOURCE).read_bytes(),
    "install.sh": INSTALL_SH,
}


class ProofCase(unittest.TestCase):
    """One fixture tree holding one executing checkout whose HEAD commits the harness and install.sh."""

    def setUp(self) -> None:
        self.tree = FixtureTree.open(prefix="candidate-install-proof", label="candidate install proof")
        self.addCleanup(self.tree.dispose)
        self.repository = SourceRepository(self.tree, "checkout")
        self.head = self.repository.commit(HARNESS_FILES, "harness")
        self.checkout = self.repository.path
        self.manifest = replace(fx.manifest(), source=SourceIdentity(
            commit=self.head, tree=self.repository.tree_of(self.head), base_commit=self.head))

    def call(self, function, *args, **kwargs):
        """Run one application step; each child's original failure reaches the tree before any conversion."""
        with observed_children(self.tree):
            return function(*args, **kwargs)

    def assertRefused(self, code: str, function, *args, **kwargs) -> VerificationError:
        with self.assertRaises(VerificationError) as caught:
            self.call(function, *args, **kwargs)
        self.assertEqual(caught.exception.code, code)
        return caught.exception

    def request(self, *, output: Path | None = None,
                channel: InstallChannel = InstallChannel.SHELL) -> proof_input.ProofRequest:
        return proof_input.ProofRequest(
            artifact_id=ARTIFACT_ID, channel=channel,
            output_dir=output or self.tree.root / "output", checkout=self.checkout, github_auth="local-config")

    def receipt(self, output: Path) -> dict:
        return json.loads((output / app.RECEIPT_NAME).read_text(encoding="utf-8"))
