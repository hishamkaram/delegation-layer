"""Retain exact release identity across fresh and stale listings."""

from __future__ import annotations

import json
from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.release_verification.publication.body import release_body
from scripts.release_tests.candidate.identity import REPOSITORY
from scripts.release_tests.publication.github.fixture import MERGED, OTHER, TAG, DeliveryCase, Fault
from scripts.release_tests.publication.github.requests import NAMES, CREATE, GENERATE, TAG_REFS, CREATE_REF, UPLOAD, LIST, CREATED, by_id


class KnownReleaseTests(DeliveryCase):
    """Once the draft exists, every read names its ID; the listing may omit it but never name another."""

    def keys(self, since: int = 0) -> list[str]:
        return [entry["key"] for entry in self.log()[since:]]

    def reset(self, original: dict, **changes) -> int:
        """Restore the pristine remote with ``changes`` and free the body paths; return the log length."""
        self.save({**original, **changes})
        for body in self.bodies.iterdir():
            body.unlink()
        return len(self.log())

    def test_created_draft_missing_from_a_complete_listing_is_confirmed_by_its_id(self):
        self.edit(lambda state: state["unlisted"].append(CREATED))
        prepared = self.prepare()
        observe = [TAG_REFS, LIST, by_id(CREATED), f"{by_id(CREATED)}/assets?per_page=100&page=1"]
        # The second listing is the latest guard's own complete inventory, which holds no published release.
        self.assertEqual(self.keys(), [TAG_REFS, LIST, LIST, GENERATE, CREATE, *observe,
                                       *([UPLOAD] * len(NAMES)), *observe])
        self.assertEqual(prepared.release_id, CREATED)
        self.assertEqual({asset.name: asset.sha256 for asset in prepared.observed.assets},
                         {name: self.expected_digest(name) for name in NAMES})

    def test_listing_lag_after_the_first_upload_is_confirmed_by_id(self):
        def hide(count: int) -> None:
            if count == 1:
                self.edit(lambda state: state["unlisted"].append(CREATED))

        prepared = self.prepare(before_upload=hide)
        self.assertEqual(prepared.release_id, CREATED)
        self.assertEqual(self.mutations(), [GENERATE, CREATE, *([UPLOAD] * len(NAMES))])
        self.assertEqual(len(prepared.observed.assets), len(NAMES))

    def test_listing_lag_around_publication_is_confirmed_by_id(self):
        patch_key = f"PATCH repos/{REPOSITORY}/releases/{CREATED}"
        prepared = self.prepare()
        original = self.state()
        listed = json.dumps([{key: value for key, value in row.items() if key != "assets"}
                             for row in original["releases"]])
        # Hidden for the whole publication, then only after the publication write; the
        # second listing is the latest guard's own inventory before the write.
        for faults in ([], [Fault(LIST, output=listed, exit=0), Fault(LIST, output=listed, exit=0),
                            Fault(LIST, output="[]", exit=0)]):
            with self.subTest(faults=len(faults)):
                calls = self.reset(original, unlisted=[] if faults else [CREATED])
                for fault in faults:
                    self.fault(fault)
                published = self.publish(prepared)
                self.assertEqual([key for key in self.keys(calls) if key.startswith(("POST", "PATCH"))],
                                 [CREATE_REF, patch_key])
                self.assertEqual((published.release_id, published.observed.draft), (CREATED, False))
                self.assertEqual(published.observed.assets, prepared.observed.assets)
                self.assertEqual(self.state()["faults"], [])

    def test_another_row_by_id_is_refused_after_the_one_creation(self):
        body = release_body(self.promotion)
        unrelated = {"id": 9, "name": "unrelated.txt", "size": 1, "state": "uploaded",
                     "digest": "sha256:" + "0" * 64}
        cases = (
            ("candidate_release_identity_conflict", {"id": CREATED + 1}, {}),
            ("github_id_invalid", {"id": str(CREATED)}, {}),
            ("candidate_release_row_invalid", {"tag_name": TAG + "0"}, {}),
            ("candidate_release_row_invalid", {"draft": "true"}, {}),
            ("candidate_release_tag_missing", {"draft": False}, {}),
            ("candidate_release_identity_mismatch", {"prerelease": True}, {}),
            ("candidate_release_target_mismatch", {"target_commitish": OTHER}, {}),
            ("candidate_release_body_mismatch", {"body": body + "\n"}, {}),
            ("candidate_release_asset_unexpected", {}, {"asset_pages": {"1": [unrelated]}}),
        )
        original = self.state()
        for code, row, state in cases:
            with self.subTest(code=code, row=row, state=state):
                calls = self.reset(original, unlisted=[CREATED], **state)
                if row:
                    self.fault(Fault(by_id(CREATED), exit=0, output=json.dumps({
                        "id": CREATED, "tag_name": TAG, "target_commitish": MERGED, "draft": True,
                        "prerelease": False, "body": body, **row})))
                self.refused(code, self.prepare)
                keys = self.keys(calls)
                self.assertIn(by_id(CREATED), keys)
                self.assertEqual([key for key in keys if key.startswith(("POST", "UPLOAD"))], [GENERATE, CREATE])

    def test_failed_read_by_id_never_adopts_the_listed_release(self):
        original = self.state()
        not_found = '{"message":"Not Found","status":"404"}'
        for fault in (Fault(by_id(CREATED)), Fault(by_id(CREATED), output=not_found)):
            with self.subTest(output=fault.output):
                calls = self.reset(original)
                self.fault(fault)
                self.refused("github_request_failed", self.prepare)
                keys = self.keys(calls)
                # Discovery, the latest guard's inventory and the confirmation each list once.
                self.assertEqual((keys[-1], keys.count(LIST)), (by_id(CREATED), 3))
                self.assertEqual([key for key in keys if key.startswith(("POST", "UPLOAD"))], [GENERATE, CREATE])

    def test_failed_read_by_id_stops_publication_before_any_write(self):
        prepared = self.prepare()
        writes = self.mutations()
        self.fault(Fault(by_id(CREATED)))
        self.refused("github_request_failed", self.publish, prepared)
        self.assertEqual((self.mutations(), self.keys()[-1]), (writes, by_id(CREATED)))
        self.assertTrue(self.state()["releases"][0]["draft"])

    def test_listing_that_names_another_release_or_fails_refuses_without_reading_by_id(self):
        row = {"tag_name": TAG, "target_commitish": MERGED, "draft": True, "prerelease": False,
               "body": release_body(self.promotion)}
        cases = (
            ("candidate_release_draft_unconfirmed",
             [Fault(LIST, exit=0, output=json.dumps([{**row, "id": 777}]))], {}),
            ("github_release_ambiguous", [Fault(LIST, exit=0, output=json.dumps(
                [{**row, "id": CREATED}, {**row, "id": 777}]))], {}),
            ("github_releases_invalid", [Fault(LIST, exit=0, output='{"rows": []}')], {}),
            ("github_request_failed", [Fault(LIST)], {}),
            ("github_releases_pagination_incomplete", [], {"release_fill": True}),
        )
        original = self.state()
        for code, faults, state in cases:
            with self.subTest(code=code):
                calls = self.reset(original, **state)
                # The initial discovery and the latest guard read the real, empty listing first.
                for fault in ([Fault(LIST, exit=0, output="[]")] * 2 if faults else []) + faults:
                    self.fault(fault)
                self.refused(code, self.prepare)
                keys = self.keys(calls)
                self.assertNotIn(by_id(CREATED), keys)
                self.assertEqual([key for key in keys if key.startswith(("POST", "UPLOAD"))], [GENERATE, CREATE])


if __name__ == "__main__":
    unittest.main()
