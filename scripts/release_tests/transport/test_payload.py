"""Keep request body staging bounded, private and closed."""

import contextlib
import errno
import hashlib
import json
import os
import stat
import unittest
from unittest.mock import patch

from scripts.acceptance.testing.resources import open_descriptors
from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification import filesystem as filesystem
from scripts.release_verification.transport import github, payload as json_codec
from scripts.release_verification.transport.github import GitHubClient
from scripts.release_tests.transport.fixture import FakeGhCase


class GitHubJsonBodyTests(FakeGhCase):
    ENDPOINT = "repos/owner/repo/git/trees"

    def test_an_original_unconverted_transport_failure_reaches_the_tree(self):
        injected = BoundedCommandError(CommandFailure.TERMINATION_FAILED)
        with self.no_launches() as launches, patch.object(GitHubClient, "json_body", side_effect=injected) as sent:
            with self.assertRaises(BoundedCommandError) as caught:
                self.send({"tree": []})
        self.assertIs(caught.exception, injected)
        self.assertEqual(sent.call_count, 1)
        self.assertIs(self.tree.unresolved, injected)
        removed, message = self.settle()
        self.assertFalse(removed)
        self.assertIn(f"(command_termination_failed): {self.root}", message)
        self.assertEqual(launches.call_count, 0)
        self.tree.remove_retained()
        self.assertFalse(self.root.exists())

    def send(self, body, *, endpoint=ENDPOINT, **options):
        options.setdefault("method", "POST")
        options.setdefault("body_path", self.work / "request.json")
        return self.client("json").json_body(endpoint, body, **options)

    def test_nested_body_reaches_gh_through_an_owned_input_file(self):
        body = {"tree": [{"path": "a/b.txt", "type": "blob", "size": 2.5, "x": None}],
                "note": "caf\u00e9", "token": "private-canary"}
        self.assertEqual(self.send(body), {"ok": True})
        encoded = json.dumps(body, allow_nan=False, sort_keys=True, separators=(",", ":"))
        invocation, path = self.invocation(), self.work / "request.json"
        self.assertEqual(invocation["body"], encoded)
        self.assertEqual(path.read_text(), encoded)
        self.assertEqual(stat.S_IMODE(path.stat().st_mode), 0o600)
        argv = invocation["argv"]
        self.assertEqual(argv[argv.index("--input") + 1], str(path))
        self.assertEqual(argv[argv.index("--method") + 1], "POST")
        self.assertIn("Content-Type: application/json", argv)
        self.assertNotIn("-f", argv)
        self.assertEqual(invocation["cwd"], os.getcwd())
        record = self.receipt["commands"][0]
        self.assertEqual(record["exit_code"], 0)
        self.assertEqual(record["body_bytes"], len(encoded))
        self.assertEqual(record["body_sha256"], hashlib.sha256(encoded.encode()).hexdigest())
        self.assert_no_secret(argv, self.receipt)

    def test_request_at_transport_bound_uses_the_owned_input_file(self):
        # Distribution archives are streamed downloads, not JSON request bodies.
        overhead = len(json.dumps({"content": ""}, separators=(",", ":")))
        body = {"content": "x" * (json_codec.MAX_REQUEST_BODY - overhead)}
        encoded = json.dumps(body, allow_nan=False, sort_keys=True, separators=(",", ":"))
        self.assertEqual(len(encoded), json_codec.MAX_REQUEST_BODY)
        self.assertEqual(self.send(body), {"ok": True})
        invocation = self.invocation()
        self.assertEqual(invocation["body"], encoded)
        argv = invocation["argv"]
        self.assertEqual(argv[argv.index("--input") + 1], str(self.work / "request.json"))
        self.assertEqual((self.work / "request.json").stat().st_size, len(encoded))
        record = self.receipt["commands"][0]
        self.assertEqual(record["body_bytes"], len(encoded))
        self.assertEqual(record["body_sha256"], hashlib.sha256(encoded.encode()).hexdigest())
        self.assertEqual(record["exit_code"], 0)

    def test_ambiguous_or_non_finite_bodies_are_rejected_before_any_effect(self):
        deep: dict = {}
        for _ in range(40):
            deep = {"k": deep}
        cases = [{"n": float("nan")}, {"n": float("inf")}, {1: "int key"}, {"t": (1, 2)},
                 {"o": object()}, {"s": {1, 2}}, deep, {"big": "x" * (json_codec.MAX_REQUEST_BODY + 1)},
                 ["not", "an", "object"], None]
        for body in cases:
            with self.subTest(body=type(body).__name__):
                with self.assertRaisesRegex(VerificationError, "github_request_body_invalid"):
                    self.send(body)
        self.assertEqual(self.receipt["commands"], [])
        self.assertFalse(self.log_path.exists())
        self.assertFalse((self.work / "request.json").exists())

    def test_a_stalled_body_write_is_refused_before_gh_starts(self):
        descriptors = open_descriptors()
        # The descriptor accepts no bytes, so the real shared writer refuses the stall.
        with patch.object(filesystem.os, "write", return_value=0):
            with self.assertRaises(VerificationError) as caught:
                self.send({"a": 1})
        error = caught.exception
        assert isinstance(error, VerificationError)
        self.assertEqual((error.code, error.stage), ("github_request_body_write_failed", "github-api"))
        self.assertIsNone(error.__cause__)
        self.assertTrue(error.__suppress_context__)
        self.assertEqual(open_descriptors(), descriptors)
        self.assertTrue((self.work / "request.json").is_file())
        self.assertFalse(self.log_path.exists())

    def failed_preparation(self, fault: contextlib.AbstractContextManager[object]) -> tuple[BaseException, list[VerificationError]]:
        """Prepare one body under ``fault`` and a body close fault; no request may follow.

        Returns the escaping exception and every typed error the client constructed.
        """
        constructed: list[VerificationError] = []

        def typed(code: str, stage: str) -> VerificationError:
            constructed.append(VerificationError(code, stage))
            return constructed[-1]

        encoded = json.dumps({"a": 1}, allow_nan=False, sort_keys=True, separators=(",", ":")).encode()
        with self.no_launches() as launches, self.closing_fault(filesystem) as closes, fault, \
                patch.object(github, "VerificationError", side_effect=typed), \
                patch.object(filesystem, "VerificationError", side_effect=typed), \
                patch.object(github, "run_bounded_command") as requests:
            with self.assertRaises(BaseException) as caught:
                self.send({"a": 1})
        self.assertEqual(len(closes), 1)
        with self.assertRaises(OSError) as closed:
            os.fstat(closes[0])
        self.assertEqual(closed.exception.errno, errno.EBADF)
        self.assertEqual((requests.call_count, launches.call_count), (0, 0))
        record = self.receipt["commands"][0]
        self.assertEqual((record["body_bytes"], record["body_sha256"]),
                         (len(encoded), hashlib.sha256(encoded).hexdigest()))
        self.assertTrue((self.work / "request.json").is_file())
        self.assertFalse(self.log_path.exists())
        return caught.exception, constructed

    def test_a_body_close_failure_alone_is_the_typed_write_failure(self):
        error, constructed = self.failed_preparation(contextlib.nullcontext())
        self.assertEqual(constructed, [error])
        assert isinstance(error, VerificationError)
        self.assertEqual((error.code, error.stage), ("github_request_body_write_failed", "github-api"))
        self.assertIsNone(error.__cause__)
        self.assertTrue(error.__suppress_context__)
        self.assertFalse(hasattr(error, "__notes__"))
        self.assertEqual((self.work / "request.json").read_text(), '{"a":1}')

    def test_a_body_close_failure_keeps_the_mapped_write_or_sync_failure(self):
        faults = {
            "write": patch.object(filesystem, "write_all", side_effect=OSError(errno.ENOSPC, "private-disk-detail")),
            "sync": patch.object(filesystem.os, "fsync", side_effect=OSError(errno.EINVAL, "private-sync-detail")),
        }
        for name, fault in faults.items():
            with self.subTest(fault=name):
                self.receipt["commands"].clear()
                (self.work / "request.json").unlink(missing_ok=True)
                error, constructed = self.failed_preparation(fault)
                self.assertEqual(len(constructed), 1)
                self.assertIs(error, constructed[0])
                assert isinstance(error, VerificationError)
                self.assertEqual((error.code, error.stage), ("github_request_body_write_failed", "github-api"))
                self.assertIsNone(error.__cause__)
                self.assertTrue(error.__suppress_context__)
                self.assertEqual(error.__notes__, ["file close failed: EIO"])

    def test_a_body_close_failure_never_replaces_an_interrupt(self):
        interrupt = KeyboardInterrupt()
        error, constructed = self.failed_preparation(patch.object(filesystem, "write_all", side_effect=interrupt))
        self.assertIs(error, interrupt)
        self.assertEqual(constructed, [])
        self.assertEqual(error.__notes__, ["file close failed: EIO"])

    def test_invalid_method_or_endpoint_is_rejected_before_the_file_is_created(self):
        with self.assertRaisesRegex(VerificationError, "github_request_method_invalid"):
            self.send({"a": 1}, method="GET")
        with self.assertRaisesRegex(VerificationError, "github_endpoint_invalid"):
            self.client("json").json_body("graphql", {"a": 1}, method="POST",
                                          body_path=self.work / "request.json")
        self.assertEqual(list(self.work.iterdir()), [])
        self.assertFalse(self.log_path.exists())

    def test_existing_or_linked_body_path_is_never_reused(self):
        existing = self.work / "existing.json"
        existing.write_text("keep")
        target = self.work / "target.json"
        target.write_text("keep")
        (self.work / "link.json").symlink_to(target)
        (self.work / "dangling.json").symlink_to(self.work / "missing.json")
        linked_parent = self.root / "linked"
        linked_parent.symlink_to(self.work)
        # A refused path component stops at the guard; an existing leaf fails to be created.
        for path, stage in ((existing, "github-api"), (self.work / "link.json", "validate-paths"),
                            (self.work / "dangling.json", "validate-paths"),
                            (linked_parent / "request.json", "validate-paths")):
            with self.subTest(path=path.name):
                with self.assertRaises(VerificationError) as caught:
                    self.send({"a": 1}, body_path=path)
                self.assertEqual((caught.exception.code, caught.exception.stage),
                                 ("github_request_body_path_invalid", stage))
        self.assertEqual((existing.read_text(), target.read_text()), ("keep", "keep"))
        self.assertFalse((self.work / "missing.json").exists())
        self.assertFalse(self.log_path.exists())


if __name__ == "__main__":
    unittest.main()
