"""Prepare release assets in the expected order."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.release_verification.publication.body import release_text
from scripts.release_tests.candidate.identity import REPOSITORY
from scripts.release_tests.publication.github.fixture import MERGED, NOTES, OTHER, TAG, DeliveryCase, Fault
from scripts.release_tests.publication.github.requests import NAMES, CREATE, GENERATE, TAG_REFS, CREATE_REF, UPLOAD, LATEST


class PreparationTests(DeliveryCase):
    def test_first_preparation_creates_one_exact_draft_and_uploads_each_basename(self):
        before = {path.name: path.read_bytes() for path in self.payload.iterdir()}
        prepared = self.prepare()
        self.assertEqual(self.mutations(), [GENERATE, CREATE, *([UPLOAD] * len(NAMES))])
        generate = next(entry for entry in self.log() if entry["key"] == GENERATE)
        # With no published release there is no previous tag to pin.
        self.assertEqual(generate["body"], {"tag_name": TAG, "target_commitish": MERGED})
        create = next(entry for entry in self.log() if entry["key"] == CREATE)
        body = release_text(NOTES, self.promotion)
        self.assertEqual(create["body"], {"tag_name": TAG, "target_commitish": MERGED, "name": TAG,
                                          "draft": True, "prerelease": False, "body": body})
        self.assertTrue(body.startswith(NOTES.rstrip() + "\n\n<details>\n"))
        self.assertEqual(prepared.observed.body, body)
        self.assertEqual([argv for argv, _cwd in self.uploads],
                         [["gh", "release", "upload", TAG, name, "--repo", REPOSITORY] for name in NAMES])
        self.assertEqual({cwd for _argv, cwd in self.uploads}, {self.payload})
        uploads = [entry for entry in self.log() if entry["key"] == UPLOAD]
        self.assertEqual({entry["cwd"] for entry in uploads}, {str(self.payload)})
        self.assertTrue(all("--clobber" not in entry["argv"] for entry in uploads))
        self.assertEqual(self.state()["refs"], {})
        self.assertEqual((prepared.observed.draft, prepared.observed.target_commit), (True, MERGED))
        self.assertEqual({asset.name: asset.sha256 for asset in prepared.observed.assets},
                         {name: self.expected_digest(name) for name in NAMES})
        self.assertEqual({path.name: path.read_bytes() for path in self.payload.iterdir()}, before)
        self.assertEqual(sorted(path.name for path in self.bodies.iterdir()),
                         ["release-draft.json", "release-notes.json"])

    def test_partial_draft_uploads_only_missing_files(self):
        present = NAMES[:3]
        release_id = self.seed_release(draft=True, names=present)
        prepared = self.prepare()
        self.assertEqual(self.mutations(), [UPLOAD] * (len(NAMES) - 3))
        self.assertEqual([argv[4] for argv, _cwd in self.uploads], list(NAMES[3:]))
        self.assertEqual(prepared.release_id, release_id)
        self.assertEqual(len(prepared.observed.assets), len(NAMES))

    def test_complete_published_release_skips_without_writes(self):
        self.seed_release(draft=False, names=NAMES, target="main", tag_commit=MERGED, latest=True)
        for resume in (False, True):
            with self.subTest(resume_published=resume):
                prepared = self.prepare(resume_published=resume)
                self.assertEqual(self.publish(prepared, resume_published=resume), prepared)
                self.assertEqual(prepared.observed.target_commit, MERGED)
        self.assertEqual(self.mutations(), [])
        # Each edge read GitHub's own latest release once per invocation.
        self.assertEqual([entry["key"] for entry in self.log()].count(LATEST), 4)
        self.assertEqual(list(self.bodies.iterdir()), [])

    def test_existing_wrong_tag_refuses_before_any_mutation(self):
        self.edit(lambda state: state["refs"].update({f"refs/tags/{TAG}": {"type": "commit", "sha": OTHER}}))
        self.refused("candidate_release_tag_mismatch", self.prepare)
        self.seed_release(draft=True, names=NAMES[:2])
        self.refused("candidate_release_tag_mismatch", self.prepare)
        self.assertEqual(self.mutations(), [])

    def test_annotated_tag_resolves_through_its_object_to_the_merged_commit(self):
        annotated = "ab" * 20
        self.edit(lambda state: (
            state["refs"].update({f"refs/tags/{TAG}": {"type": "tag", "sha": annotated}}),
            state["tag_objects"].update({annotated: {"type": "commit", "sha": OTHER}})))
        self.refused("candidate_release_tag_mismatch", self.prepare)
        self.assertEqual(self.mutations(), [])
        self.edit(lambda state: state["tag_objects"].update({annotated: {"type": "commit", "sha": MERGED}}))
        prepared = self.prepare()
        self.assertEqual(prepared.observed.target_commit, MERGED)
        self.publish(prepared)
        self.assertNotIn(CREATE_REF, self.mutations())
        self.assertIn(f"GET repos/{REPOSITORY}/git/tags/{annotated}", [entry["key"] for entry in self.log()])

    def test_prefix_sibling_tag_is_absence_and_publish_creates_the_exact_tag(self):
        sibling = f"refs/tags/{TAG}0"
        self.edit(lambda state: state["refs"].update({sibling: {"type": "commit", "sha": OTHER}}))
        self.publish(self.prepare())
        create = next(entry for entry in self.log() if entry["key"] == CREATE_REF)
        self.assertEqual(create["body"], {"ref": f"refs/tags/{TAG}", "sha": MERGED})
        self.assertEqual(self.state()["refs"][sibling], {"type": "commit", "sha": OTHER})

    def test_failed_or_malformed_tag_lookup_is_never_absence(self):
        cases = (
            ("github_request_failed", Fault(TAG_REFS)),
            ("github_response_invalid", Fault(TAG_REFS, output="not json", exit=0)),
            ("candidate_tag_refs_invalid", Fault(TAG_REFS, output='{"ref": "refs/tags/x"}', exit=0)),
            ("candidate_tag_refs_invalid", Fault(TAG_REFS, output='[{"ref": "refs/heads/x"}]', exit=0)),
            ("candidate_tag_refs_invalid", Fault(TAG_REFS, output='[{"ref": 7}]', exit=0)),
            ("github_object_invalid", Fault(TAG_REFS, output='["refs/tags/x"]', exit=0)),
            ("candidate_tag_refs_invalid", Fault(TAG_REFS, exit=0, output="[" + ",".join(
                [f'{{"ref": "refs/tags/{TAG}{n}"}}' for n in range(101)]) + "]")),
            ("candidate_tag_refs_invalid", Fault(TAG_REFS, exit=0, output=(
                f'[{{"ref": "refs/tags/{TAG}"}}, {{"ref": "refs/tags/{TAG}"}}]'))),
        )
        for code, fault in cases:
            with self.subTest(code=code, output=fault.output):
                self.fault(fault)
                self.refused(code, self.prepare)
        self.assertEqual(self.mutations(), [])

    def test_failed_tag_resolution_after_exact_listing_stops(self):
        self.fault(Fault(TAG_REFS, output=f'[{{"ref": "refs/tags/{TAG}"}}]', exit=0))
        self.refused("command_failed", self.prepare)
        self.assertEqual(self.mutations(), [])

    def test_draft_with_absent_tag_must_target_the_merged_commit(self):
        self.seed_release(draft=True, names=NAMES[:1], target="main")
        self.refused("candidate_release_target_mismatch", self.prepare)
        self.assertEqual(self.mutations(), [])

    def test_published_release_without_its_tag_or_assets_refuses(self):
        self.seed_release(draft=False, names=NAMES, target=MERGED)
        self.refused("candidate_release_tag_missing", self.prepare)
        self.edit(lambda state: (state["refs"].update({f"refs/tags/{TAG}": {"type": "commit", "sha": MERGED}}),
                                 state["releases"][0]["assets"].pop()))
        self.refused("candidate_release_published_incomplete", self.prepare)
        self.assertEqual(self.mutations(), [])

    def test_conflicting_extra_or_unfinished_assets_refuse_without_writes(self):
        cases = (
            ("candidate_release_asset_conflict", {"digest": "sha256:" + "0" * 64}),
            ("candidate_release_asset_conflict", {"size": 1}),
            ("candidate_release_asset_unexpected", {"name": "unrelated.txt"}),
            ("candidate_release_asset_not_uploaded", {"state": "starter"}),
            ("candidate_release_asset_invalid", {"digest": None}),
            ("candidate_release_asset_invalid", {"digest": "md5:" + "0" * 32}),
            ("candidate_release_asset_invalid", {"size": "12"}),
            ("github_id_invalid", {"id": 0}),
        )
        self.seed_release(draft=True, names=NAMES[:2])
        original = self.state()
        for code, change in cases:
            with self.subTest(code=code, change=change):
                self.save(original)
                self.edit(lambda state: state["releases"][0]["assets"][0].update(change))
                self.refused(code, self.prepare)
        self.assertEqual(self.mutations(), [])

    def test_resume_refuses_every_draft_tag_or_upload_mutation(self):
        self.refused("candidate_resume_mutation_refused", self.prepare, resume_published=True)
        self.seed_release(draft=True, names=NAMES[:2])
        self.refused("candidate_resume_mutation_refused", self.prepare, resume_published=True)
        self.edit(lambda state: state["releases"].clear())
        self.seed_release(draft=True, names=NAMES)
        prepared = self.prepare()
        self.refused("candidate_resume_mutation_refused", self.publish, prepared, resume_published=True)
        self.assertEqual(self.mutations(), [])


if __name__ == "__main__":
    unittest.main()
