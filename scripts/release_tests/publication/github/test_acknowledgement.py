"""Accept only exact acknowledgements of release mutations."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.release_tests.candidate.identity import REPOSITORY
from scripts.release_tests.publication.github.fixture import DeliveryCase, Fault
from scripts.release_tests.publication.github.requests import NAMES, CREATE, GENERATE, CREATE_REF, UPLOAD


class MutationAcknowledgementTests(DeliveryCase):
    def test_unknown_draft_acknowledgement_stops_after_one_call(self):
        for code, fault in (("candidate_release_ack_invalid", Fault(CREATE, output='{"id": 9}', exit=0, apply=True)),
                            ("github_request_failed", Fault(CREATE, apply=True))):
            with self.subTest(code=code):
                self.edit(lambda state: state["releases"].clear())
                for body in self.bodies.iterdir():
                    body.unlink()
                self.fault(fault)
                calls = len(self.log())
                self.refused(code, self.prepare)
                self.assertEqual([entry["key"] for entry in self.log()[calls:]][-1], CREATE)
        self.assertEqual(self.mutations(), [GENERATE, CREATE, GENERATE, CREATE])
        for body in self.bodies.iterdir():
            body.unlink()
        self.prepare()
        self.assertEqual(self.mutations().count(CREATE), 2)
        self.assertEqual(self.mutations().count(UPLOAD), len(NAMES))

    def test_failed_upload_stops_without_retry_or_inferred_success(self):
        self.seed_release(draft=True)
        self.fault(Fault(UPLOAD, apply=True))
        self.refused("command_failed", self.prepare)
        self.assertEqual(self.mutations(), [UPLOAD])
        self.assertEqual(self.log()[-1]["key"], UPLOAD)
        self.prepare()
        self.assertEqual(self.mutations(), [UPLOAD] * len(NAMES))

    def test_existing_draft_body_path_is_never_reused(self):
        (self.bodies / "release-draft.json").write_bytes(b"{}")
        self.refused("github_request_body_path_invalid", self.prepare)
        self.assertEqual(self.mutations(), [GENERATE])
        (self.bodies / "release-draft.json").unlink()
        self.refused("github_request_body_path_invalid", self.prepare)
        self.assertEqual((self.mutations(), self.state()["releases"]), ([GENERATE], []))

    def test_unknown_tag_or_publish_acknowledgement_stops_after_one_call(self):
        prepared = self.prepare()
        self.fault(Fault(CREATE_REF, output='{"ref": "refs/tags/other"}', exit=0, apply=True))
        self.refused("candidate_tag_ack_invalid", self.publish, prepared)
        self.assertEqual(self.mutations()[-1], CREATE_REF)
        (self.bodies / "tag-ref.json").unlink()
        patch_key = f"PATCH repos/{REPOSITORY}/releases/{prepared.release_id}"
        self.fault(Fault(patch_key, output='{"draft": false}', exit=0, apply=True))
        self.refused("candidate_release_ack_invalid", self.publish, prepared)
        self.assertEqual(self.mutations()[-2:], [CREATE_REF, patch_key])
        (self.bodies / "release-publish.json").unlink()
        published = self.publish(prepared)
        self.assertFalse(published.observed.draft)
        self.assertEqual(self.mutations().count(CREATE_REF), 1)
        self.assertEqual(self.mutations().count(patch_key), 1)


if __name__ == "__main__":
    unittest.main()
