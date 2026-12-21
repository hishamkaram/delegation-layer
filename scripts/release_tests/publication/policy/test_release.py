"""Decide release preparation and publication from observed assets."""

from __future__ import annotations

from dataclasses import replace
from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.release_verification.candidate.inventory import MANIFEST_PATH
from scripts.release_verification.candidate.inventory import payload_paths
from scripts.release_verification.publication.contract import Absent
from scripts.release_verification.publication.release import ObservedRelease
from scripts.release_verification.publication.release import ReleaseAsset
from scripts.release_verification.publication.release import decide_release
from scripts.release_verification.publication.body import release_body
from scripts.release_verification.publication.body import release_text
from scripts.release_tests.publication.policy.fixture import VERSION, TAG, BUILD, MERGED, TGZ, payload_files, promotion_for, release, ContractCase


class ReleaseDecisionTests(ContractCase):
    PROMOTION = promotion_for()
    ALL = payload_paths(VERSION)

    def decide(self, observed, *, resume_published: bool = False):
        return decide_release(promotion=self.PROMOTION, observed=observed, resume_published=resume_published)

    def test_absent_release_creates_a_draft_with_every_payload_file(self):
        plan = self.decide(Absent.ABSENT)
        self.assertEqual((plan.create_draft, plan.upload, plan.publish), (True, self.ALL, True))

    def test_partial_matching_draft_uploads_only_the_missing_assets(self):
        present = (MANIFEST_PATH, "checksums.txt", TGZ)
        plan = self.decide(release(*present))
        self.assertFalse(plan.create_draft)
        self.assertEqual(plan.upload, tuple(name for name in self.ALL if name not in present))
        self.assertTrue(plan.publish)

    def test_complete_draft_only_remains_to_be_published(self):
        plan = self.decide(release(*self.ALL))
        self.assertEqual((plan.create_draft, plan.upload, plan.publish), (False, (), True))

    def test_complete_public_release_is_skipped(self):
        for resume in (False, True):
            with self.subTest(resume_published=resume):
                self.assertTrue(self.decide(release(*self.ALL, draft=False), resume_published=resume).complete)

    def test_public_release_with_missing_assets_is_refused(self):
        self.assertCode("candidate_release_published_incomplete", self.decide,
                        release(*self.ALL[1:], draft=False))

    def test_release_targeting_a_commit_other_than_the_built_source_is_refused(self):
        self.assertCode("candidate_release_target_mismatch", self.decide, release(*self.ALL, target="f" * 40))
        self.assertCode("candidate_release_target_mismatch", self.decide,
                        release(*self.ALL, draft=False, target="f" * 40))

    def test_other_tag_or_prerelease_is_refused(self):
        self.assertCode("candidate_release_identity_mismatch", self.decide, release(*self.ALL, tag="v0.1.36"))
        self.assertCode("candidate_release_identity_mismatch", self.decide, release(*self.ALL, prerelease=True))

    def test_unexpected_asset_is_refused_even_beside_matching_assets(self):
        observed = release(MANIFEST_PATH)
        observed = replace(observed, assets=observed.assets + (ReleaseAsset(name="notes.txt", sha256="8" * 64),))
        self.assertCode("candidate_release_asset_unexpected", self.decide, observed)

    def test_asset_with_different_bytes_is_refused(self):
        self.assertCode("candidate_release_asset_conflict", self.decide,
                        release(MANIFEST_PATH, TGZ, digests={TGZ: "8" * 64}))

    def test_resume_never_creates_uploads_or_publishes(self):
        for observed in (Absent.ABSENT, release(MANIFEST_PATH), release(*self.ALL)):
            with self.subTest(observed=observed):
                self.assertCode("candidate_resume_mutation_refused", self.decide, observed,
                                resume_published=True)

    def test_missing_malformed_or_tampered_body_is_refused_for_draft_and_published(self):
        lines = release_body(self.PROMOTION).split("\n")
        source_line = next(line for line in lines if BUILD in line)
        subject = lines[6]
        bodies = {
            "missing": "", "trailing_newline": "\n".join(lines) + "\n",
            "truncated": "\n".join(lines[:-1]), "source": "\n".join(lines).replace(source_line, source_line.replace(BUILD, "f" * 40)),
            "subject": "\n".join(lines[:6] + ["8" * 64 + subject[64:]] + lines[7:]),
            "other_candidate": release_body(promotion_for(payload_files(**{TGZ: b"other\n"}))),
        }
        for draft in (True, False):
            for resume in (False, True):
                for label, body in bodies.items():
                    with self.subTest(draft=draft, resume_published=resume, body=label):
                        self.assertCode("candidate_release_body_mismatch", self.decide,
                                        release(*self.ALL, draft=draft, body=body), resume_published=resume)

    def test_composed_body_is_accepted_for_draft_and_published(self):
        composed = release_text("Notes\r\n", self.PROMOTION)
        self.assertEqual(self.decide(release(*self.ALL[1:], body=composed)).upload, self.ALL[:1])
        for resume in (False, True):
            with self.subTest(resume_published=resume):
                self.assertTrue(self.decide(release(*self.ALL, draft=False, body=composed),
                                            resume_published=resume).complete)

    def test_identity_and_target_refusals_precede_the_body_check(self):
        self.assertCode("candidate_release_identity_mismatch", self.decide,
                        release(*self.ALL, tag="v0.1.36", body=""))
        self.assertCode("candidate_release_target_mismatch", self.decide, release(*self.ALL, target="f" * 40, body=""))

    def test_inconsistent_listing_is_not_an_observation(self):
        asset = ReleaseAsset(name=TGZ, sha256="8" * 64)
        self.assertCode("candidate_release_observation_invalid", ObservedRelease, tag=TAG, target_commit=MERGED,
                        draft=True, prerelease=False, assets=(asset, asset), body="")
        self.assertCode("candidate_release_observation_invalid", ReleaseAsset, name=TGZ, sha256="8" * 63)
        self.assertCode("candidate_release_observation_invalid", ObservedRelease, tag=TAG, target_commit=MERGED,
                        draft=1, prerelease=False, assets=(), body="")
        self.assertCode("candidate_release_observation_invalid", ObservedRelease, tag=TAG, target_commit=MERGED,
                        draft=True, prerelease=False, assets=(), body=None)


if __name__ == "__main__":
    unittest.main()
