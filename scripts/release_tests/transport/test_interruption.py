"""An interrupted read starts again; a write is never sent twice."""

import contextlib
import json
from unittest.mock import patch
import unittest

from scripts.acceptance.evidence.source import VerificationError
from scripts.acceptance.processes.control.run import run_bounded_command
from scripts.release_verification.transport import github
from scripts.release_tests.transport.fixture import FakeGhCase
from scripts.release_tests.transport.test_download import archive_digest


# A signed download address must never leave the client.
DROPPED = 'Get "https://storage.example/archive?sig=private-canary": EOF\n'
CUT_ARCHIVE = b"PK\x03\x04cut"
BLOB_SHA = "f4b2d150488c7591719aeb17c9912136bdc78cea"


class InterruptedRequestTests(FakeGhCase):
    def setUp(self):
        super().setUp()
        self.now, self.sleeps = 0.0, []
        for name, replacement in (("monotonic", lambda: self.now), ("sleep", self.sleeps.append)):
            patcher = patch.object(github, name, replacement)
            patcher.start()
            self.addCleanup(patcher.stop)

    def dropping(self, drops: int, *, mode: str = "json", diagnostic: str = DROPPED, total: int = 0, **extra: str):
        return self.client(mode, FIXTURE_DROPS=str(drops), FIXTURE_DIAGNOSTIC=diagnostic, FIXTURE_BYTES=str(total),
                           **extra)

    @contextlib.contextmanager
    def attempt_limits(self, *, seconds: float):
        """Let every attempt use ``seconds`` of the fake clock; yield the time limit that each one received."""
        limits: list[float] = []

        def run(*args, timeout: float, **options):
            limits.append(timeout)
            self.now += seconds
            return run_bounded_command(*args, timeout=timeout, **options)

        with patch.object(github, "run_bounded_command", run):
            yield limits

    def attempts(self) -> int:
        return len((self.root / "invocation.json.attempts").read_text())

    def outcomes(self) -> list[tuple[object, object]]:
        return [(record["exit_code"], record.get("failure_category")) for record in self.receipt["commands"]]

    def test_an_interrupted_read_returns_the_complete_answer(self):
        self.assertEqual(self.dropping(2).json("repos/owner/repo"), {"ok": True})
        self.assertEqual((self.attempts(), self.sleeps), (3, [1, 2]))
        self.assertEqual(self.outcomes(), [(1, "connection_error"), (1, "connection_error"), (0, None)])
        self.assert_no_secret(self.receipt)

    def test_a_diagnostic_longer_than_an_exact_blob_limit_still_repeats(self):
        body = self.dropping(1, mode="stream", total=8).raw_blob("owner/repo", BLOB_SHA, limit=8)
        self.assertEqual((len(body), self.attempts()), (8, 2))

    def test_repeated_interruptions_stop_after_three_attempts(self):
        with self.assertRaises(VerificationError) as caught:
            self.dropping(9).json("repos/owner/repo")
        self.assertEqual((caught.exception.code, caught.exception.stage), ("github_request_failed", "github-api"))
        self.assertEqual((self.attempts(), self.sleeps), (3, [1, 2]))
        self.assert_no_secret(caught.exception, self.receipt)

    def test_a_permanent_answer_is_final(self):
        with self.assertRaisesRegex(VerificationError, "github_request_failed"):
            self.dropping(1, diagnostic="gh: Not Found (HTTP 404)\n").json("repos/owner/repo")
        self.assertEqual((self.outcomes(), self.sleeps), ([(1, "permanent_http_error")], []))

    def test_no_attempt_starts_after_the_deadline(self):
        def late(_delay: float) -> None:
            self.now = github.REQUEST_TIMEOUT

        with patch.object(github, "sleep", late), self.assertRaisesRegex(VerificationError, "github_request_failed"):
            self.dropping(1).json("repos/owner/repo")
        self.assertEqual(self.attempts(), 1)

    def test_a_repeated_read_gets_only_the_time_that_is_left(self):
        with self.attempt_limits(seconds=30) as limits:
            self.dropping(2).json("repos/owner/repo")
        self.assertEqual(limits, [github.REQUEST_TIMEOUT - spent for spent in (0, 30, 60)])
        with self.attempt_limits(seconds=100) as limits:
            self.dropping(4, mode="stream", total=4096).download_artifact(
                "owner/repo", 17, self.work / "artifact.zip", limit=4096)
        self.assertEqual(limits, [github.DOWNLOAD_TIMEOUT - spent for spent in (0, 100)])

    def test_a_write_is_sent_once_even_when_its_answer_is_lost(self):
        for number, method in enumerate(("POST", "PATCH", "PUT", "DELETE"), 1):
            with self.subTest(method=method), self.assertRaisesRegex(VerificationError, "github_request_failed"):
                self.dropping(9).json("repos/owner/repo/releases/17", method=method)
            self.assertEqual(self.attempts(), number)
        with self.assertRaisesRegex(VerificationError, "github_request_failed"):
            self.dropping(9).json_body("repos/owner/repo/releases", {"draft": True}, method="POST",
                                       body_path=self.work / "body.json")
        self.assertEqual((self.attempts(), self.sleeps), (5, []))

    def test_an_interrupted_archive_starts_again_from_an_empty_file(self):
        total = 4096
        result = self.dropping(1, mode="stream", total=total).download_artifact(
            "owner/repo", 17, self.work / "artifact.zip", limit=total)
        self.assertEqual((result.size, result.sha256), (total, archive_digest(total)))
        self.assertEqual(result.path.stat().st_size, total)
        self.assertEqual([(record["bytes"], record["sha256"]) for record in self.receipt["commands"]],
                         [(len(CUT_ARCHIVE), None), (total, archive_digest(total))])
        self.assertNotIn("private-canary", json.dumps(self.receipt))

    def test_a_server_error_with_a_body_is_not_mistaken_for_an_archive(self):
        page = "<html>unicorn</html>"
        result = self.dropping(1, mode="stream", total=4096, diagnostic="gh: HTTP 502\n", FIXTURE_BODY=page
                               ).download_artifact("owner/repo", 17, self.work / "artifact.zip", limit=4096)
        self.assertEqual((result.size, result.sha256), (4096, archive_digest(4096)))
        self.assertEqual([(record["bytes"], record["writer_failure"], record.get("failure_category"))
                          for record in self.receipt["commands"]],
                         [(0, "github_artifact_header_invalid", "server_error"), (4096, None, None)])
        with self.assertRaisesRegex(VerificationError, "github_request_failed"):
            self.dropping(9, mode="stream", diagnostic="gh: Not Found (HTTP 404)\n", FIXTURE_BODY=page
                          ).download_artifact("owner/repo", 17, self.work / "missing.zip", limit=4096)
        self.assertEqual((self.attempts(), (self.work / "missing.zip").stat().st_size), (3, 0))

    def test_an_archive_that_never_completes_keeps_only_the_last_partial(self):
        with self.assertRaisesRegex(VerificationError, "github_request_failed"):
            self.dropping(9, mode="stream", total=4096).download_artifact(
                "owner/repo", 17, self.work / "artifact.zip", limit=4096)
        self.assertEqual((self.work / "artifact.zip").read_bytes(), CUT_ARCHIVE)
        self.assertEqual([record["sha256"] for record in self.receipt["commands"]], [None] * 3)


if __name__ == "__main__":
    unittest.main()
