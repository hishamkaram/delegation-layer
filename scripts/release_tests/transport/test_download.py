"""Stream complete archives or retain explicit partial evidence."""

import contextlib
import errno
import hashlib
import os
import stat
import tracemalloc
import unittest
from unittest.mock import Mock, patch

from scripts.acceptance.testing.resources import open_descriptors
from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.transport import github
from scripts.release_tests.transport.fixture import FakeGhCase, stalled_write


_MIB = 1 << 20

# A finite stand-in for ``gh``: it logs its own invocation, then behaves per FIXTURE_MODE.


def archive_digest(total: int) -> str:
    """Digest of the bytes the fake ``gh`` streams in ``stream`` mode."""
    digest = hashlib.sha256(b"PK\x03\x04")
    block, left = bytes(range(256)) * 4096, total - 4
    while left > 0:
        digest.update(block[:left])
        left -= len(block)
    return digest.hexdigest()


class GitHubArtifactDownloadTests(FakeGhCase):
    @contextlib.contextmanager
    def refused_by_writer(self, error: BoundedCommandError):
        """The owner delivers bytes that cannot be stored, then fails with ``error`` (no real child)."""
        def run(argv, environment, *, sink, **options):
            with self.assertRaises(OSError):
                sink(b"PK\x03\x04")
            raise error

        with patch.object(github, "run_bounded_command", side_effect=run), \
                patch.object(github, "write_all", side_effect=OSError(errno.ENOSPC, "private-disk-detail")):
            yield

    def download(self, mode: str, *, total: int = 0, limit: int = 64 * _MIB,
                 name: str = "artifact.zip", **options):
        client = self.client(mode, FIXTURE_BYTES=str(total))
        return client.download_artifact("owner/repo", 17, self.work / name, limit=limit, **options)

    def test_multi_megabyte_archive_streams_to_a_new_file_with_an_exact_digest(self):
        total = 16 * _MIB
        tracemalloc.start()
        try:
            result = self.download("stream", total=total, limit=total)
            peak = tracemalloc.get_traced_memory()[1]
        finally:
            tracemalloc.stop()
        self.assertLess(peak, 4 * _MIB)
        expected = archive_digest(total)
        self.assertEqual((result.path, result.size, result.sha256),
                         (self.work / "artifact.zip", total, expected))
        stored = hashlib.sha256()
        with result.path.open("rb") as source:
            for block in iter(lambda: source.read(_MIB), b""):
                stored.update(block)
        self.assertEqual(stored.hexdigest(), expected)
        self.assertEqual(stat.S_IMODE(result.path.stat().st_mode), 0o600)
        argv = self.invocation()["argv"]
        self.assertIn("Accept: application/vnd.github+json", argv)
        self.assertEqual(argv[-1], "repos/owner/repo/actions/artifacts/17/zip")
        record = self.receipt["commands"][0]
        self.assertEqual((record["exit_code"], record["bytes"], record["sha256"], record["limit"]),
                         (0, total, expected, total))
        self.assert_no_secret(argv, self.receipt)

    def test_output_beyond_the_limit_fails_and_closes_the_child(self):
        with self.assertRaisesRegex(VerificationError, "command_output_exceeded"):
            self.download("stream", total=3 * _MIB, limit=_MIB)
        partial = self.work / "artifact.zip"
        self.assertEqual(partial.stat().st_size, _MIB)
        self.assert_child_closed()
        record = self.receipt["commands"][0]
        self.assertEqual((record["bytes"], record["sha256"]), (_MIB, None))
        self.assertIsInstance(record["exit_code"], int)

    def test_timeout_retains_the_partial_and_request_evidence_until_closure_is_proven(self):
        with self.assertRaisesRegex(VerificationError, "command_timeout"):
            self.download("hang", total=4, timeout=1)
        assert isinstance(self.tree.unresolved, VerificationError)
        self.assertEqual(self.tree.unresolved.code, "command_timeout")
        self.assertLessEqual((self.work / "artifact.zip").stat().st_size, 4)
        self.assertIsNone(self.receipt["commands"][0]["sha256"])
        removed, message = self.settle()
        self.assertFalse(removed)
        self.assertIn(f"command_timeout): {self.root}", message)
        self.assertTrue((self.work / "artifact.zip").is_file())
        self.assertTrue(self.log_path.is_file())
        self.assert_child_closed()
        self.tree.remove_retained()
        self.assertFalse(self.root.exists())
        self.assertEqual(open_descriptors(), self.descriptors)

    def test_unrecognized_or_missing_header_fails_without_a_usable_file(self):
        for mode in ("bad-header", "empty"):
            with self.subTest(mode=mode):
                with self.assertRaisesRegex(VerificationError, "github_artifact_header_invalid"):
                    self.download(mode, name=mode + ".zip")
                self.assertEqual((self.work / (mode + ".zip")).stat().st_size, 0)
                self.assertIsNone(self.receipt["commands"][-1]["sha256"])

    def test_gh_failure_after_output_is_not_a_complete_download(self):
        with self.assertRaisesRegex(VerificationError, "github_request_failed"):
            self.download("fail", total=1024)
        record = self.receipt["commands"][0]
        self.assertEqual((record["exit_code"], record["bytes"], record["sha256"]), (3, 1024, None))
        self.assertEqual((self.work / "artifact.zip").stat().st_size, 1024)

    def test_short_write_then_failure_accounts_for_the_bytes_actually_stored(self):
        real_write, calls, stored_bytes = os.write, [], 0

        def short_then_full_disk(descriptor, data):
            nonlocal stored_bytes
            calls.append(descriptor)
            # Pipe reads may split the ZIP header from its body. Fail after the
            # same stored-byte budget regardless of the producer's chunking.
            if stored_bytes == 100:
                raise OSError(errno.ENOSPC, "private-disk-detail")
            written = real_write(descriptor, bytes(data[:100 - stored_bytes]))
            stored_bytes += written
            return written

        with patch.object(github.os, "write", side_effect=short_then_full_disk):
            with self.assertRaisesRegex(VerificationError, "github_download_write_failed"):
                self.download("stream", total=_MIB)
        record = self.receipt["commands"][0]
        stored = (self.work / "artifact.zip").stat().st_size
        self.assertEqual((stored, record["bytes"]), (100, 100))
        self.assertEqual((record["sha256"], record["writer_failure"], record["close_failed"]),
                         (None, "github_download_write_failed", False))
        self.assert_child_closed()
        self.assert_no_secret(self.receipt)

    def test_close_failure_after_a_complete_write_publishes_no_success(self):
        with self.closing_fault():
            with self.assertRaisesRegex(VerificationError, "github_download_close_failed") as caught:
                self.download("stream", total=_MIB)
        assert isinstance(caught.exception.__cause__, OSError)
        self.assertEqual(caught.exception.__cause__.errno, errno.EIO)
        record = self.receipt["commands"][0]
        self.assertEqual((record["bytes"], record["sha256"], record["close_failed"],
                          record["exit_code"]), (_MIB, None, True, 0))
        self.assertEqual((self.work / "artifact.zip").stat().st_size, _MIB)

    def test_close_failure_keeps_a_closed_primary_failure(self):
        with self.closing_fault():
            with self.assertRaisesRegex(VerificationError, "github_artifact_header_invalid") as caught:
                self.download("bad-header")
        self.assertEqual(caught.exception.__notes__, ["download file close failed: EIO"])
        record = self.receipt["commands"][0]
        self.assertEqual((record["writer_failure"], record["close_failed"], record["sha256"]),
                         ("github_artifact_header_invalid", True, None))

    def test_unknown_wait_keeps_the_canonical_closure_failure_with_close_and_writer_faults(self):
        closure = BoundedCommandError(CommandFailure.TERMINATION_TIMEOUT)
        capture = BoundedCommandError(CommandFailure.CAPTURE_UNAVAILABLE)
        capture.__cause__ = closure
        with self.no_launches() as launches, self.closing_fault(), self.refused_by_writer(capture):
            with self.assertRaisesRegex(VerificationError, "command_capture_unavailable") as caught:
                self.download("stream", total=_MIB)
        self.assertIs(self.tree.unresolved, caught.exception)
        self.assertIs(caught.exception.__cause__, capture)
        self.assertIs(capture.__cause__, closure)
        self.assertEqual(caught.exception.__notes__, ["download file close failed: EIO"])
        record = self.receipt["commands"][0]
        self.assertEqual((record["exit_code"], record["writer_failure"], record["close_failed"],
                          record["sha256"]), (None, "github_download_write_failed", True, None))
        self.assert_retained_then_removed(launches)

    def assert_retained_then_removed(self, launches: Mock) -> None:
        """Disposal retains the evidence; only the zero-launch oracle permits its removal."""
        removed, message = self.settle()
        self.assertFalse(removed)
        assert isinstance(self.tree.unresolved, VerificationError)
        self.assertIn(f"{self.tree.unresolved.code}): {self.root}", message)
        self.assertTrue((self.work / "artifact.zip").is_file())
        self.assertEqual(launches.call_count, 0)
        self.tree.remove_retained()
        self.assertFalse(self.root.exists())
        self.assertEqual(open_descriptors(), self.descriptors)

    def assert_refusal(self, reason: CommandFailure, exit_code: int | None, expected: str,
                       retained: bool) -> None:
        error = BoundedCommandError(reason, exit_code)
        with self.no_launches() as launches, self.refused_by_writer(error):
            with self.assertRaisesRegex(VerificationError, expected):
                self.download("stream", total=_MIB)
        self.assertEqual(self.receipt["commands"][-1]["exit_code"], exit_code)
        self.assertEqual(self.tree.unresolved is not None, retained)
        if retained:
            self.assert_retained_then_removed(launches)
            return
        removed, message = self.settle()
        self.assertEqual((removed, self.root.exists(), message), (True, False, ""))
        self.assertEqual(launches.call_count, 0)

    def test_writer_refusal_is_named_when_the_wait_is_proven_and_the_tree_is_removed(self):
        self.assert_refusal(CommandFailure.CAPTURE_UNAVAILABLE, -9,
                            "github_download_write_failed", retained=False)

    def test_output_exceeded_with_a_proven_wait_removes_the_tree(self):
        self.assert_refusal(CommandFailure.OUTPUT_EXCEEDED, -9, "command_output_exceeded",
                            retained=False)

    def test_capture_failure_with_an_unknown_wait_keeps_its_code_and_retains_the_tree(self):
        self.assert_refusal(CommandFailure.CAPTURE_UNAVAILABLE, None,
                            "command_capture_unavailable", retained=True)

    def test_termination_timeout_keeps_its_code_and_retains_the_tree(self):
        self.assert_refusal(CommandFailure.TERMINATION_TIMEOUT, None,
                            "command_termination_timeout", retained=True)

    def test_termination_failure_keeps_its_code_and_retains_the_tree(self):
        self.assert_refusal(CommandFailure.TERMINATION_FAILED, None,
                            "command_termination_failed", retained=True)

    def test_closed_failure_removes_the_tree_and_consumes_the_pins(self):
        with self.assertRaisesRegex(VerificationError, "github_artifact_header_invalid"):
            self.download("bad-header")
        self.assertTrue((self.work / "artifact.zip").is_file())
        self.assertTrue(self.log_path.is_file())
        self.assertIsNone(self.tree.unresolved)
        removed, message = self.settle()
        self.assertEqual((removed, self.root.exists(), message), (True, False, ""))

    def test_filesystem_write_failure_is_explicit_and_closes_the_child(self):
        fault = OSError(errno.ENOSPC, "private-disk-detail")
        with patch.object(github, "write_all", side_effect=fault):
            with self.assertRaisesRegex(VerificationError, "github_download_write_failed"):
                self.download("stream", total=_MIB)
        self.assert_child_closed()
        self.assert_no_secret(self.receipt)

    def test_a_stalled_filesystem_write_is_the_same_explicit_failure(self):
        with patch.object(github, "write_all", side_effect=stalled_write):
            with self.assertRaisesRegex(VerificationError, "github_download_write_failed"):
                self.download("stream", total=_MIB)
        self.assert_child_closed()
        self.assertEqual(self.receipt["commands"][0]["writer_failure"], "github_download_write_failed")

    def test_destination_is_created_once_and_never_follows_a_link(self):
        existing = self.work / "existing.zip"
        existing.write_text("keep")
        target = self.work / "target.zip"
        target.write_text("keep")
        (self.work / "link.zip").symlink_to(target)
        (self.work / "dangling.zip").symlink_to(self.work / "missing.zip")
        linked_parent = self.root / "linked"
        linked_parent.symlink_to(self.work)
        for name, stage in (("existing.zip", "github-api"), ("link.zip", "validate-paths"),
                            ("dangling.zip", "validate-paths")):
            with self.subTest(name=name):
                with self.assertRaises(VerificationError) as caught:
                    self.download("stream", total=1024, name=name)
                self.assertEqual((caught.exception.code, caught.exception.stage),
                                 ("github_download_destination_invalid", stage))
        with self.assertRaises(VerificationError) as caught:
            self.client("stream").download_artifact(
                "owner/repo", 17, linked_parent / "artifact.zip", limit=_MIB)
        self.assertEqual((caught.exception.code, caught.exception.stage),
                         ("github_download_destination_invalid", "validate-paths"))
        self.assertEqual((existing.read_text(), target.read_text()), ("keep", "keep"))
        self.assertFalse((self.work / "missing.zip").exists())
        self.assertFalse(self.log_path.exists())

    def test_invalid_request_is_rejected_before_any_effect(self):
        client = self.client("stream")
        destination = self.work / "artifact.zip"
        for repo, artifact, limit, code in (
                ("owner/repo?x=1", 17, _MIB, "github_download_invalid"),
                ("owner/{repo}", 17, _MIB, "github_download_invalid"),
                ("../repo", 17, _MIB, "github_download_invalid"),
                ("owner/..", 17, _MIB, "github_download_invalid"),
                ("./repo", 17, _MIB, "github_download_invalid"),
                ("owner/repo", 17, 0, "github_download_invalid"),
                ("owner/repo", 17, True, "github_download_invalid"),
                ("owner/repo", 0, _MIB, "github_id_invalid"),
                ("owner/repo", True, _MIB, "github_id_invalid")):
            with self.subTest(repo=repo, artifact=artifact, limit=limit):
                with self.assertRaisesRegex(VerificationError, code):
                    client.download_artifact(repo, artifact, destination, limit=limit)
        self.assertFalse(destination.exists())
        self.assertFalse(self.log_path.exists())
        self.assertEqual(self.receipt["commands"], [])


if __name__ == "__main__":
    unittest.main()
