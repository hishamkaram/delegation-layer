"""Generate and bind release notes to an exact distribution."""

from __future__ import annotations

import json
from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.release_verification.publication.body import VERIFICATION_SUMMARY
from scripts.release_verification.publication.body import release_body
from scripts.release_verification.publication.body import release_text
from scripts.acceptance.evidence.source import MAX_OUTPUT
from scripts.release_tests.candidate.identity import REPOSITORY
from scripts.release_tests.candidate.distribution import manifest_bytes, payload_files
from scripts.release_tests.publication.github.fixture import MERGED, NOTES, TAG, DeliveryCase, Fault, promotion
from scripts.release_tests.publication.github.requests import NAMES, CREATE, GENERATE, CREATE_REF, UPLOAD


# Generated notes whose release replies exceed the default output limit, far below the 1 MiB release page.
LARGE_NOTES = NOTES + "".join(f"* Change {n} by @maintainer in #{n}\n" for n in range(2000))


class ReleaseBodyTests(DeliveryCase):
    def ack(self, **changes) -> str:
        """A creation or publication reply naming the exact release except for ``changes``."""
        return json.dumps({"id": 501, "tag_name": TAG, "target_commitish": MERGED, "draft": True,
                           "prerelease": False, "body": release_body(self.promotion), **changes})

    def test_missing_null_or_malformed_body_is_never_an_observation(self):
        for draft in (True, False):
            for change in ({"body": None}, {"body": 7}, {"body": ["text"]}, None):
                with self.subTest(draft=draft, change=change):
                    self.edit(lambda state: state["releases"].clear())
                    self.seed_release(draft=draft, names=NAMES, tag_commit=None if draft else MERGED)
                    self.edit(lambda state: state["releases"][0].pop("body") if change is None
                              else state["releases"][0].update(change))
                    self.refused("candidate_release_row_invalid", self.prepare)
        self.assertEqual(self.mutations(), [])

    def test_existing_release_with_another_body_is_refused_and_never_rewritten(self):
        exact = release_body(self.promotion)
        changed = payload_files(**{NAMES[-1]: b"other bytes\n"})
        other = release_body(promotion(changed, manifest_bytes(changed)))
        bodies = ("", exact + "\n", exact.replace(self.expected_digest(NAMES[0]), "0" * 64), other)
        for draft in (True, False):
            for resume in (False, True):
                for body in bodies:
                    with self.subTest(draft=draft, resume_published=resume, body=body[:20]):
                        self.edit(lambda state: state["releases"].clear())
                        self.seed_release(draft=draft, names=NAMES, tag_commit=None if draft else MERGED)
                        self.edit(lambda state: state["releases"][0].update(body=body))
                        self.refused("candidate_release_body_mismatch", self.prepare, resume_published=resume)
                        self.assertEqual(self.state()["releases"][0]["body"], body)
        self.assertEqual(self.mutations(), [])

    def test_draft_acknowledgement_with_another_body_stops_without_retry(self):
        # The legacy machine-only body is not the composed body this draft was created with.
        for body in ("rewritten", release_body(self.promotion)):
            with self.subTest(body=body[:20]):
                self.edit(lambda state: state["releases"].clear())
                for path in self.bodies.iterdir():
                    path.unlink()
                calls = len(self.mutations())
                self.fault(Fault(CREATE, output=self.ack(body=body), exit=0, apply=True))
                self.refused("candidate_release_ack_invalid", self.prepare)
                self.assertEqual(self.mutations()[calls:], [GENERATE, CREATE])
                self.assertEqual(self.log()[-1]["key"], CREATE)
        (self.bodies / "release-draft.json").unlink()
        self.prepare()
        self.assertEqual(self.mutations()[4:], [*([UPLOAD] * len(NAMES))])

    def test_large_draft_acknowledgement_is_read_within_the_release_page_limit(self):
        self.edit(lambda state: state.update(notes=LARGE_NOTES))
        body = release_text(LARGE_NOTES, self.promotion)
        self.assertTrue(MAX_OUTPUT < len(body.encode()) < 2 * MAX_OUTPUT)
        prepared = self.prepare()
        self.assertEqual(self.mutations(), [GENERATE, CREATE, *([UPLOAD] * len(NAMES))])
        create = next(entry for entry in self.log() if entry["key"] == CREATE)
        self.assertEqual(create["body"]["body"], body)
        self.assertEqual((prepared.observed.body, self.state()["releases"][0]["body"]), (body, body))

    def test_body_lost_after_an_exact_draft_acknowledgement_is_refused_not_prepared(self):
        self.edit(lambda state: state.update(rewrite_body=""))
        self.refused("candidate_release_body_mismatch", self.prepare)
        self.assertEqual(self.mutations(), [GENERATE, CREATE])
        self.assertEqual(self.state()["releases"][0]["body"], "")
        for body in self.bodies.iterdir():
            body.unlink()
        self.refused("candidate_release_body_mismatch", self.prepare)
        self.assertEqual(self.mutations(), [GENERATE, CREATE])

    def test_publication_acknowledgement_with_another_body_stops_after_one_call(self):
        prepared = self.prepare()
        patch_key = f"PATCH repos/{REPOSITORY}/releases/{prepared.release_id}"
        self.fault(Fault(patch_key, output=self.ack(id=prepared.release_id, draft=False, body="x"),
                         exit=0, apply=True))
        self.refused("candidate_release_ack_invalid", self.publish, prepared)
        self.assertEqual(self.mutations()[-2:], [CREATE_REF, patch_key])
        self.assertEqual(self.log()[-1]["key"], patch_key)

    def test_failed_or_malformed_notes_generation_stops_before_any_write(self):
        def reply(**changes) -> str:
            value = {"name": TAG, "body": NOTES, **changes}
            return json.dumps({key: item for key, item in value.items() if item is not ...})

        cases = (
            ("github_request_failed", Fault(GENERATE)),
            ("github_request_failed", Fault(GENERATE, output='{"message":"Not Found","status":"404"}')),
            ("github_response_invalid", Fault(GENERATE, output="not json", exit=0)),
            *(("candidate_release_notes_invalid", Fault(GENERATE, output=output, exit=0)) for output in (
                "[]", reply(name=...), reply(name=7), reply(body=...), reply(body=None), reply(body=7),
                reply(body=""), reply(body=" \r\n\t"), reply(body=f"x\n{VERIFICATION_SUMMARY}\n"))),
        )
        for code, fault in cases:
            with self.subTest(code=code, output=fault.output):
                for path in self.bodies.iterdir():
                    path.unlink()
                calls = len(self.mutations())
                self.fault(fault)
                self.refused(code, self.prepare)
                self.assertEqual(self.mutations()[calls:], [GENERATE])
                self.assertEqual((self.state()["releases"], self.state()["refs"], self.uploads), ([], {}, []))
                self.assertFalse((self.bodies / "release-draft.json").exists())

    def test_existing_composed_release_is_accepted_and_never_regenerated(self):
        composed = "Edited notes\r\n\r\n" + release_text(NOTES, self.promotion).removeprefix(NOTES.rstrip())
        self.seed_release(draft=True, names=NAMES[:2], body=composed)
        prepared = self.prepare()
        self.assertEqual((prepared.observed.body, self.mutations()), (composed, [UPLOAD] * (len(NAMES) - 2)))
        patch_key = f"PATCH repos/{REPOSITORY}/releases/{prepared.release_id}"
        # Publication acknowledges the body it read and accepted, never the recomputed legacy text.
        self.fault(Fault(patch_key, output=self.ack(id=prepared.release_id, draft=False,
                                                    body=release_body(self.promotion)), exit=0, apply=True))
        self.refused("candidate_release_ack_invalid", self.publish, prepared)
        (self.bodies / "release-publish.json").unlink()
        published = self.publish(prepared)
        self.assertEqual((published.observed.draft, published.observed.body), (False, composed))
        for resume in (False, True):
            self.assertEqual(self.prepare(resume_published=resume).observed.body, composed)
        self.assertNotIn(GENERATE, [entry["key"] for entry in self.log()])
        self.assertEqual(self.state()["releases"][0]["body"], composed)

    def test_large_publication_acknowledgement_is_read_within_the_release_page_limit(self):
        # A seeded complete draft, so a creation reply can never fail in place of the publication reply.
        composed = release_text(LARGE_NOTES, self.promotion)
        self.assertTrue(MAX_OUTPUT < len(composed.encode()) < 2 * MAX_OUTPUT)
        self.seed_release(draft=True, names=NAMES, body=composed)
        prepared = self.prepare()
        self.assertEqual((self.mutations(), prepared.observed.body), ([], composed))
        published = self.publish(prepared)
        patch_key = f"PATCH repos/{REPOSITORY}/releases/{prepared.release_id}"
        self.assertEqual(self.mutations(), [CREATE_REF, patch_key])
        self.assertEqual((published.observed.draft, published.observed.body), (False, composed))
        self.assertEqual(self.state()["releases"][0]["body"], composed)

    def test_body_lost_after_an_exact_publication_acknowledgement_is_refused_not_published(self):
        prepared = self.prepare()
        patch_key = f"PATCH repos/{REPOSITORY}/releases/{prepared.release_id}"
        self.edit(lambda state: state.update(rewrite_body="rewritten"))
        self.refused("candidate_release_body_mismatch", self.publish, prepared)
        writes = self.mutations()
        self.assertEqual(writes[-2:], [CREATE_REF, patch_key])
        for resume in (False, True):
            self.refused("candidate_release_body_mismatch", self.publish, prepared, resume_published=resume)
        self.assertEqual(self.mutations(), writes)
        self.assertEqual(self.state()["releases"][0]["body"], "rewritten")


if __name__ == "__main__":
    unittest.main()
