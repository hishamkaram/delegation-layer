"""Request raw blobs by validated repository and source identity."""

import unittest
from unittest.mock import patch

from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.transport import github, request as gh_request
from scripts.release_tests.transport.fixture import FakeGhCase


BLOB_SHA = "f4b2d150488c7591719aeb17c9912136bdc78cea"


class GitHubRawBlobTests(FakeGhCase):
    """One GET of one Git blob under its fixed raw media type; the bytes are returned unparsed."""

    def blob(self, mode: str, *, total: int = 0, limit: int = 1 << 20, sha: str = BLOB_SHA) -> bytes:
        return self.client(mode, FIXTURE_BYTES=str(total)).raw_blob("owner/repo", sha, limit=limit)

    def test_one_get_with_the_raw_media_type_returns_the_exact_bytes(self):
        total = 1564
        value = self.blob("stream", total=total, limit=total)
        expected = b"PK\x03\x04" + (bytes(range(256)) * 4096)[:total - 4]
        self.assertEqual(value, expected)
        self.assertEqual(self.invocation()["argv"], [
            "api", "--method", "GET", "-H", "Accept: application/vnd.github.raw+json",
            "-H", f"X-GitHub-Api-Version: {gh_request.API_VERSION}", f"repos/owner/repo/git/blobs/{BLOB_SHA}"])
        self.assertEqual([(record["name"], record["method"], record["exit_code"]) for record in self.receipt["commands"]],
                         [("github-api", "GET", 0)])
        self.assertEqual(self.receipt["commands"][0]["endpoint"], f"repos/owner/repo/git/blobs/{BLOB_SHA}")

    def test_malformed_repository_sha_or_limit_is_refused_before_any_request(self):
        client = self.client("json")
        cases = {
            "repo": [("owner/..", BLOB_SHA, 10), ("../repo", BLOB_SHA, 10), ("repo", BLOB_SHA, 10)],
            "sha": [("owner/repo", sha, 10) for sha in (BLOB_SHA[:39], BLOB_SHA.upper(), "g" * 40,
                                                      BLOB_SHA + "0", "a" * 64, BLOB_SHA + "\n", 17)],
            "limit": [("owner/repo", BLOB_SHA, limit) for limit in (0, -1, True, 1.0, "10")],
        }
        with self.no_launches() as launches:
            for kind, rows in cases.items():
                for repo, sha, limit in rows:
                    with self.subTest(kind=kind, value=repr((repo, sha, limit))), \
                            self.assertRaises(VerificationError) as caught:
                        client.raw_blob(repo, sha, limit=limit)
                    self.assertEqual((caught.exception.code, caught.exception.stage),
                                     ("github_raw_blob_invalid", "github-api"))
        self.assertEqual((launches.call_count, self.receipt["commands"]), (0, []))
        self.assertFalse(self.log_path.exists())

    def test_overflow_and_nonzero_exit_keep_their_codes_after_one_attempt(self):
        for mode, total, code in (("stream", 2048, "command_output_exceeded"), ("fail", 16, "github_request_failed")):
            with self.subTest(mode=mode):
                self.receipt["commands"].clear()
                with self.assertRaises(VerificationError) as caught:
                    self.blob(mode, total=total, limit=1024)
                self.assertEqual((caught.exception.code, caught.exception.stage), (code, "github-api"))
                self.assertEqual(len(self.receipt["commands"]), 1)
                self.assert_child_closed()
        self.assertIsNone(self.tree.unresolved)

    def test_launch_and_unproven_wait_failures_propagate_canonically_without_retry(self):
        for failure in (CommandFailure.START_FAILED, CommandFailure.TIMEOUT):
            with self.subTest(failure=failure):
                self.receipt["commands"].clear()
                with patch.object(github, "run_bounded_command",
                                  side_effect=BoundedCommandError(failure)) as run, \
                        self.assertRaises(VerificationError) as caught:
                    self.blob("json")
                self.assertEqual((caught.exception.code, caught.exception.stage), (failure.value, "github-api"))
                self.assertIsInstance(caught.exception.__cause__, BoundedCommandError)
                self.assertEqual(run.call_count, 1)
                self.assertEqual(self.receipt["commands"][0]["exit_code"], None)
        # The unproven Wait is the tree's to retain; its fixture never launched a child.
        assert isinstance(self.tree.unresolved, VerificationError)
        self.assertEqual(self.tree.unresolved.code, "command_timeout")
        removed, message = self.settle()
        self.assertFalse(removed)
        self.assertIn("command_timeout", message)
        self.tree.remove_retained()


if __name__ == "__main__":
    unittest.main()
