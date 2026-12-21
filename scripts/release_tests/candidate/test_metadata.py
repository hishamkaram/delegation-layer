"""Reject invalid workflow, attempt and artifact metadata."""

from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_verification.candidate.inventory import MAX_CONTAINER_BYTES
from scripts.release_tests.candidate.identity import ARTIFACT_ID, OTHER_COMMIT, RUN_ATTEMPT, RUN_ID
from scripts.release_tests.candidate.hosted import DOWNLOAD, ENDPOINTS
from scripts.release_tests.candidate.fixtures import CandidateArtifactCase
from scripts.release_tests.candidate.changes import BEFORE_DOWNLOAD, _DELETE, setting


class MetadataRefusalTests(CandidateArtifactCase):
    def refused_before_download(self, code: str, change) -> None:
        self.log_path.unlink(missing_ok=True)
        self.refused(code, self.serve(change=change).locator)
        requested = self.requested()
        self.assertTrue(requested)
        self.assertEqual(requested, BEFORE_DOWNLOAD[:len(requested)])
        self.assertEqual(self.payload_names(), [])

    def test_foreign_repository_workflow_artifact_and_attempt_are_refused_before_download(self):
        cases = (
            ("candidate_repository_mismatch", setting("repository", "full_name", "other/delegation-layer")),
            ("github_id_invalid", setting("repository", "id", "1368219645")),
            ("candidate_workflow_mismatch", setting("workflow", "path", ".github/workflows/release.yml")),
            ("candidate_workflow_mismatch", setting("attempt", "workflow_id", 361347599)),
            ("candidate_artifact_mismatch", setting("artifact", "id", ARTIFACT_ID + 1)),
            ("candidate_artifact_mismatch", setting("artifact", "name", "untrusted-payload")),
            ("candidate_artifact_mismatch", setting("artifact", "workflow_run", "id", RUN_ID + 1)),
            ("candidate_artifact_mismatch", setting("artifact", "workflow_run", "repository_id", 7)),
            ("candidate_artifact_mismatch", setting("artifact", "workflow_run", "head_repository_id", 7)),
            ("candidate_attempt_mismatch", setting("attempt", "id", RUN_ID + 1)),
            ("candidate_source_mismatch", setting("attempt", "run_attempt", RUN_ATTEMPT - 1)),
            ("candidate_attempt_mismatch", setting("attempt", "repository", "id", 7)),
            ("candidate_attempt_mismatch", setting("attempt", "head_repository", "id", 7)),
            ("candidate_source_mismatch", setting("attempt", "head_sha", OTHER_COMMIT)),
            ("candidate_artifact_expired", setting("artifact", "expired", True)),
        )
        for code, change in cases:
            with self.subTest(code=code):
                self.refused_before_download(code, change)

    def test_digest_size_and_field_types_are_refused_before_download(self):
        cases = (
            ("candidate_field_invalid", setting("artifact", "digest", None)),
            ("candidate_field_invalid", setting("artifact", "expired", "false")),
            ("candidate_field_invalid", setting("artifact", "expired", _DELETE)),
            ("candidate_field_invalid", setting("artifact", "size_in_bytes", True)),
            ("candidate_field_invalid", setting("artifact", "size_in_bytes", 0)),
            ("candidate_artifact_too_large", setting("artifact", "size_in_bytes", MAX_CONTAINER_BYTES + 1)),
            ("candidate_field_invalid", setting("workflow", "state", _DELETE)),
            ("candidate_field_invalid", setting("attempt", "path", None)),
            ("candidate_field_invalid", setting("attempt", "status", 3)),
            ("candidate_field_invalid", setting("attempt", "head_sha", "HEAD")),
            ("github_id_invalid", setting("attempt", "workflow_id", _DELETE)),
            ("github_object_invalid", setting("attempt", "repository", None)),
            ("github_object_invalid", setting("artifact", "workflow_run", [])),
        )
        for code, change in cases:
            with self.subTest(code=code, change=change):
                self.refused_before_download(code, change)

    def test_a_reply_that_is_not_an_object_or_is_missing_keeps_its_github_error(self):
        served = self.serve(change=lambda replies: replies.update(workflow=[1]))
        self.refused("github_object_invalid", served.locator)
        served = self.serve()
        routes = self.routes_path.read_text().replace(ENDPOINTS["attempt"], "missing")
        self.routes_path.write_text(routes)
        self.refused("github_request_failed", served.locator)
        self.assertNotIn(DOWNLOAD, self.requested())


if __name__ == "__main__":
    unittest.main()
