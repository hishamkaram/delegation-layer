"""Registry delivery and idempotent resumes."""

from __future__ import annotations

import json
from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.release_verification.publication.contract import Absent
from scripts.release_verification.publication.contract import Delivery
from scripts.release_verification.publication.package import decide_npm
from scripts.release_verification.publication.package import npm_package
from scripts.release_verification.published.registry import PackageIdentity
from scripts.release_verification.published.registry import npm_integrity
from scripts.release_verification.published.registry import npm_shasum
from scripts.release_verification.published.registry import parse_npm_view
from scripts.release_verification.published.registry import registry_tarball_url
from scripts.release_tests.publication.policy.fixture import VERSION, BUILD, TGZ, payload_files, manifest_for, ContractCase


class NpmDecisionTests(ContractCase):
    TGZ_BYTES = payload_files()[TGZ]
    MANIFEST = manifest_for(payload_files())

    def identity(self, data: bytes, *, version: str = VERSION) -> PackageIdentity:
        return PackageIdentity(name="delegation-layer", version=version, integrity=npm_integrity(data),
                               shasum=npm_shasum(data), tarball=registry_tarball_url(version), git_head=None)

    def test_package_identity_comes_from_the_exact_candidate_tgz(self):
        expected = npm_package(self.MANIFEST, self.TGZ_BYTES)
        self.assertEqual((expected.integrity, expected.shasum),
                         (npm_integrity(self.TGZ_BYTES), npm_shasum(self.TGZ_BYTES)))
        self.assertCode("candidate_npm_package_digest_mismatch", npm_package, self.MANIFEST, b"repacked\n")

    def test_absent_publishes_and_matching_skips(self):
        expected = npm_package(self.MANIFEST, self.TGZ_BYTES)
        self.assertIs(decide_npm(expected=expected, observed=Absent.ABSENT, resume_published=False),
                      Delivery.ACT)
        for resume in (False, True):
            self.assertIs(decide_npm(expected=expected, observed=self.identity(self.TGZ_BYTES),
                                     resume_published=resume), Delivery.SKIP)

    def test_canonical_view_parser_output_with_the_build_commit_is_accepted(self):
        raw = json.dumps({"name": "delegation-layer", "version": VERSION, "gitHead": BUILD,
                          "dist": {"integrity": npm_integrity(self.TGZ_BYTES),
                                   "shasum": npm_shasum(self.TGZ_BYTES),
                                   "tarball": registry_tarball_url(VERSION)}}).encode()
        observed = parse_npm_view(raw, VERSION, release_commit=BUILD)
        self.assertIs(decide_npm(expected=npm_package(self.MANIFEST, self.TGZ_BYTES), observed=observed,
                                 resume_published=False), Delivery.SKIP)

    def test_registry_digest_mismatch_is_refused(self):
        self.assertCode("candidate_npm_conflict", decide_npm,
                        expected=npm_package(self.MANIFEST, self.TGZ_BYTES),
                        observed=self.identity(b"other package bytes\n"), resume_published=False)

    def test_other_version_is_refused(self):
        self.assertCode("candidate_npm_identity_mismatch", decide_npm,
                        expected=npm_package(self.MANIFEST, self.TGZ_BYTES),
                        observed=self.identity(self.TGZ_BYTES, version="0.1.36"), resume_published=False)

    def test_resume_never_publishes(self):
        self.assertCode("candidate_resume_mutation_refused", decide_npm,
                        expected=npm_package(self.MANIFEST, self.TGZ_BYTES), observed=Absent.ABSENT,
                        resume_published=True)


if __name__ == "__main__":
    unittest.main()
