"""Require a complete asset inventory."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.release_tests.publication.github.fixture import DeliveryCase
from scripts.release_tests.publication.github.requests import NAMES


class AssetListingTests(DeliveryCase):
    def setUp(self):
        super().setUp()
        self.seed_release(draft=True)

    def rows(self, page: int, count: int = 100) -> list[dict]:
        return [{"id": 1000 * page + n, "name": f"other-{page}-{n}", "size": 1, "state": "uploaded",
                 "digest": "sha256:" + "0" * 64} for n in range(count)]

    def test_late_duplicate_id_or_name_is_refused_after_the_full_listing(self):
        duplicate_id = {**self.rows(2, 1)[0], "id": 1000}
        self.edit(lambda state: state["asset_pages"].update({"1": self.rows(1), "2": [duplicate_id]}))
        self.refused("candidate_release_asset_duplicate", self.prepare)
        late_name = {**self.rows(2, 1)[0], "name": "other-1-0"}
        self.edit(lambda state: state["asset_pages"].update({"2": [late_name]}))
        self.refused("candidate_release_asset_duplicate", self.prepare)
        self.assertEqual(self.mutations(), [])

    def test_malformed_page_and_full_final_page_never_end_the_listing(self):
        for code, pages in (("github_release_assets_invalid", {"1": {"rows": []}}),
                            ("github_release_assets_invalid", {"1": self.rows(1, 101)}),
                            ("github_release_assets_invalid", {"1": self.rows(1), "2": {"late": True}}),
                            ("github_object_invalid", {"1": ["row"]})):
            with self.subTest(code=code):
                self.edit(lambda state: state.update(asset_pages=pages))
                self.refused(code, self.prepare)
        self.edit(lambda state: state.update(asset_pages={}, asset_fill=True))
        error = self.refused("github_release_assets_pagination_incomplete", self.prepare)
        self.assertEqual(error.stage, "github-release-assets")
        listed = [entry["key"] for entry in self.log() if "/assets?" in entry["key"]]
        self.assertTrue(listed[-1].endswith("per_page=100&page=100"))
        self.assertEqual(self.mutations(), [])

    def test_short_page_completes_the_listing_without_reading_further(self):
        listed = [{"id": 700 + index, "name": name, "size": len(self.payload.joinpath(name).read_bytes()),
                   "state": "uploaded", "digest": "sha256:" + self.expected_digest(name)}
                  for index, name in enumerate(NAMES)]
        self.edit(lambda state: state["asset_pages"].update({"1": listed, "2": {"late": True}}))
        prepared = self.prepare()
        self.assertEqual(len(prepared.observed.assets), len(NAMES))
        self.assertFalse(any(entry["key"].endswith("&page=2") for entry in self.log()))
        self.assertEqual(self.mutations(), [])


if __name__ == "__main__":
    unittest.main()
