"""Observe one exact hosted artifact through the real loader."""

from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.acceptance.testing.record_fixtures import object_at
from scripts.acceptance.testing.record_fixtures import array_at
from scripts.acceptance.evidence.digests import sha
from scripts.release_verification.candidate.locator import CANDIDATE_WORKFLOW_PATH
from scripts.release_verification.candidate.inventory import MANIFEST_PATH
from scripts.release_verification.candidate.encoding import parse_manifest
from scripts.release_verification.candidate.inventory import payload_paths
from scripts.release_tests.candidate.identity import ARTIFACT_ID, COMMIT, REPOSITORY, REPOSITORY_ID, RUN_ATTEMPT, RUN_ID, VERSION, WORKFLOW_ID
from scripts.release_tests.candidate.hosted import FULL_SEQUENCE
from scripts.release_tests.candidate.fixtures import CandidateArtifactCase
from scripts.release_tests.candidate.changes import setting


class LoadTests(CandidateArtifactCase):
    def test_exact_candidate_loads_once_and_returns_independent_observations(self):
        served = self.serve()
        loaded = self.load(served.locator)
        self.assertEqual(self.requested(), FULL_SEQUENCE)
        self.assert_only_github_children()
        payload = loaded.payload
        self.assertEqual(sorted(child.name for child in payload.iterdir()), list(payload_paths(VERSION)))
        for name, data in served.files.items():
            self.assertEqual((payload / name).read_bytes(), data)
        self.assertEqual((payload / MANIFEST_PATH).read_bytes(), served.manifest)
        self.assertEqual(loaded.manifest, parse_manifest(served.manifest))
        container = served.container.read_bytes()
        self.assertEqual((loaded.container.size, loaded.container.sha256), (len(container), sha(container)))
        self.assertEqual(loaded.container.path.read_bytes(), container)
        record = loaded.observation_record()
        self.assertEqual(record, {
            "candidate_id": sha(served.manifest), "repository": REPOSITORY, "repository_id": REPOSITORY_ID,
            "version": VERSION, "source_commit": COMMIT,
            "workflow": {"id": WORKFLOW_ID, "path": CANDIDATE_WORKFLOW_PATH, "state": "active"},
            "attempt": {"run_id": RUN_ID, "run_attempt": RUN_ATTEMPT, "workflow_id": WORKFLOW_ID,
                        "head_sha": COMMIT, "path": CANDIDATE_WORKFLOW_PATH,
                        "status": "completed", "conclusion": "success"},
            "artifact": {"id": ARTIFACT_ID, "name": f"development-candidate-{RUN_ID}-{RUN_ATTEMPT}",
                         "size": len(container), "sha256": sha(container), "run_id": RUN_ID,
                         "head_sha": COMMIT},
            "container": {"path": str(loaded.container.path), "size": len(container),
                          "sha256": sha(container)},
            "payload": {"path": str(payload), "files": list(payload_paths(VERSION))},
        })
        object_at(record, "workflow")["state"] = "edited"
        array_at(record, "payload", "files").clear()
        self.assertEqual(object_at(loaded.observation_record(), "workflow")["state"], "active")
        self.assertEqual(object_at(loaded.observation_record(), "payload")["files"], list(payload_paths(VERSION)))

    def test_workflow_and_attempt_state_are_recorded_not_gated(self):
        def change(replies):
            replies["workflow"]["state"] = "disabled_manually"
            replies["attempt"].update(conclusion="failure", path=CANDIDATE_WORKFLOW_PATH + "@refs/heads/task")
        loaded = self.load(self.serve(change=change).locator)
        self.assertEqual(loaded.workflow.state, "disabled_manually")
        self.assertEqual((loaded.attempt.conclusion, loaded.attempt.path),
                         ("failure", CANDIDATE_WORKFLOW_PATH + "@refs/heads/task"))
        in_progress = self.serve(change=setting("attempt", "conclusion", None))
        self.assertIsNone(self.load(in_progress.locator).attempt.conclusion)


if __name__ == "__main__":
    unittest.main()
