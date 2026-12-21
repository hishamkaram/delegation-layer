"""Admission, credentials and the CLI publication boundary."""

import contextlib
import io
import os
from pathlib import Path
import unittest
from unittest.mock import patch

from scripts.release_verification.publication import cli
from scripts.release_verification.publication import admission as hosted, credentials as publication_auth
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_tests.candidate.identity import ARTIFACT_ID, REPOSITORY
from scripts.release_tests.publication.environment import SECRETS, environment


class BoundaryTests(unittest.TestCase):
    def test_hosted_context_requires_trusted_main_but_accepts_later_attempts(self):
        self.assertEqual(hosted.hosted_run(environment()).run_attempt, 2)
        for key, value in (("GITHUB_REF", "refs/heads/task"), ("GITHUB_EVENT_NAME", "pull_request"),
                           ("GITHUB_REPOSITORY", "fork/repo"), ("GITHUB_RUN_ATTEMPT", "0"),
                           ("GITHUB_WORKFLOW_REF", REPOSITORY + "/.github/workflows/other.yml@refs/heads/main")):
            with self.subTest(key=key), self.assertRaises(VerificationError):
                hosted.hosted_run(environment(**{key: value}))

    def test_credentials_are_separated_and_missing_credentials_refuse(self):
        result = publication_auth._environments(environment(), Path("/config"), resume_published=False)
        self.assertEqual(result.github["GH_TOKEN"], SECRETS["GH_TOKEN"])
        self.assertEqual(result.tap["GH_TOKEN"], SECRETS["HOMEBREW_TAP_TOKEN"])
        self.assertEqual(result.npm["NPM_TOKEN"], SECRETS["NPM_TOKEN"])
        self.assertNotIn("GH_TOKEN", result.npm)
        self.assertNotIn("NPM_TOKEN", result.github)
        for name in SECRETS:
            env = environment()
            del env[name]
            with self.subTest(name=name), self.assertRaises(VerificationError):
                publication_auth._environments(env, Path("/config"), resume_published=False)

    def test_invalid_cli_inputs_refuse_before_the_output_owner_runs(self):
        for changes in ({"ARTIFACT_ID": ""}, {"ARTIFACT_ID": "0"}, {"ARTIFACT_ID": "x"},
                        {"RESUME_PUBLISHED": "yes"}):
            with self.subTest(changes=changes), patch.dict(os.environ, environment(
                    **{"ARTIFACT_ID": str(ARTIFACT_ID), "RESUME_PUBLISHED": "false", **changes})), \
                    patch.object(cli, "publish_candidate") as publisher, \
                    contextlib.redirect_stderr(io.StringIO()) as error:
                self.assertEqual(cli.main(["--output-dir", "/output"]), 1)
                self.assertIn("publication_input_invalid", error.getvalue())
                publisher.assert_not_called()

    def test_cli_parses_only_real_artifact_identity_and_boolean_resume(self):
        with patch.dict(os.environ, environment(ARTIFACT_ID=str(ARTIFACT_ID), RESUME_PUBLISHED="true")), \
                patch.object(cli, "publish_candidate", return_value=0) as publisher:
            self.assertEqual(cli.main(["--output-dir", "/output"]), 0)
        request = publisher.call_args.args[0]
        self.assertEqual((request.artifact_id, request.resume_published), (ARTIFACT_ID, True))


if __name__ == "__main__":
    unittest.main()
