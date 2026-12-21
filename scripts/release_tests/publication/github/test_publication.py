"""Publish a prepared release."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.release_verification.publication.observation import PreparedRelease
from scripts.release_tests.candidate.identity import REPOSITORY
from scripts.release_tests.publication.github.fixture import MERGED, DeliveryCase
from scripts.release_tests.publication.github.requests import NAMES, CREATE_REF


class PublicationTests(DeliveryCase):
    def test_publish_creates_the_tag_then_publishes_the_same_complete_release_once(self):
        prepared = self.prepare()
        uploads = len(self.uploads)
        published = self.publish(prepared)
        patch_key = f"PATCH repos/{REPOSITORY}/releases/{prepared.release_id}"
        self.assertEqual(self.mutations()[-2:], [CREATE_REF, patch_key])
        publish = next(entry for entry in self.log() if entry["key"] == patch_key)
        self.assertEqual(publish["body"], {"draft": False, "make_latest": "true"})
        self.assertEqual(len(self.uploads), uploads)
        self.assertEqual((published.release_id, published.observed.draft, published.observed.target_commit),
                         (prepared.release_id, False, MERGED))
        self.assertEqual(published.observed.assets, prepared.observed.assets)
        writes = len(self.mutations())
        self.assertEqual(self.publish(prepared), published)
        self.assertEqual(self.prepare(), published)
        self.assertEqual(len(self.mutations()), writes)

    def test_existing_merged_tag_is_published_without_ref_creation(self):
        self.seed_release(draft=True, names=NAMES, tag_commit=MERGED)
        self.publish(self.prepare())
        self.assertEqual(self.mutations(), [f"PATCH repos/{REPOSITORY}/releases/51"])

    def test_publish_refuses_incomplete_or_different_release_without_writes(self):
        self.seed_release(draft=True, names=NAMES)
        prepared = self.prepare()
        self.refused("candidate_release_not_prepared", self.publish,
                     PreparedRelease(release_id=prepared.release_id + 1, observed=prepared.observed))
        self.edit(lambda state: state["releases"][0]["assets"].pop())
        self.refused("candidate_release_not_prepared", self.publish, prepared)
        self.edit(lambda state: state["releases"].clear())
        # The listing may lag behind the prepared release; only its failed read by ID refuses.
        self.refused("github_request_failed", self.publish, prepared)
        self.assertEqual(self.mutations(), [])


if __name__ == "__main__":
    unittest.main()
