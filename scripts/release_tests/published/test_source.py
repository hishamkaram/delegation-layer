"""Immutable GitHub source reads retry only complete, recognized server and connection failures."""

from __future__ import annotations

import hashlib
import json
import sys
import unittest
from unittest.mock import patch

from scripts.acceptance.evidence import source as commands
from scripts.acceptance.evidence.source import CommandExitError, VerificationError
from scripts.acceptance.processes.control.contracts import BoundedCommandError, BoundedCommandResult, CommandFailure
from scripts.release_tests.release_fixture import FixtureTree
from scripts.release_verification.published import source as source
from scripts.release_verification.published import release as latest_release
from scripts.release_verification.transport import repeat as source_retry
from scripts.release_verification.ports import ConsumerPorts


BODY = b"# fixture skill\n"
SHA = hashlib.sha1(b"blob 16\0" + BODY, usedforsecurity=False).hexdigest()
LISTING = f"truncated\tfalse\nskills/agent-integration/SKILL.md\tblob\t100644\t{SHA}\t{len(BODY)}\n".encode()
SECRET = "source-read-secret-canary"


def http_error(status: int, *, message: str = "Server failure", exit_code: int = 1):
    return CommandExitError("source-read", exit_code, f"gh: {message} (HTTP {status})\n".encode())


class Clock:
    def __init__(self):
        self.now = 0.0
        self.sleeps: list[float] = []
        self.oversleep = 0.0
        self.failure: BaseException | None = None

    def monotonic(self):
        return self.now

    def sleep(self, duration):
        self.sleeps.append(duration)
        if self.failure is not None:
            raise self.failure
        self.now += duration + self.oversleep


class Reads:
    def __init__(self, clock: Clock, outcomes: list[bytes | BaseException], durations=()):
        self.clock, self.outcomes = clock, list(outcomes)
        self.durations = list(durations)
        self.calls: list[dict] = []

    def __call__(self, receipt, name, argv, env, *, capture=False, capture_stderr=False,
                 timeout=30, cwd=None):
        self.calls.append({"name": name, "argv": list(argv), "capture": capture,
                           "capture_stderr": capture_stderr, "timeout": timeout})
        receipt["commands"].append({"name": name, "argv": list(argv), "exit_code": 0})
        self.clock.now += self.durations.pop(0) if self.durations else 0
        result = self.outcomes.pop(0)
        if isinstance(result, BaseException):
            raise result
        return result


class PublishedSourceTests(unittest.TestCase):
    def setUp(self):
        self.clock = Clock()
        self.receipt: dict = {"commands": []}

    def fetch(self, reads):
        ports = ConsumerPorts(run=reads, which=lambda _: None)
        with patch.object(source_retry, "monotonic", self.clock.monotonic, create=True), \
                patch.object(source_retry, "sleep", self.clock.sleep, create=True):
            return source.fetch_skill_manifest(ports, self.receipt, "owner/repo", "a" * 40,
                                               {"GH_TOKEN": SECRET})

    def test_transient_tree_and_blob_reads_reach_verified_content(self):
        reads = Reads(self.clock, [http_error(503, message=f"Server failure {SECRET}"),
                                  LISTING, http_error(502), BODY])
        manifest = self.fetch(reads)
        self.assertEqual(manifest.digests(), {"SKILL.md": hashlib.sha256(BODY).hexdigest()})
        self.assertEqual(self.clock.sleeps, [1, 1])
        self.assertEqual(len(reads.calls), 4)
        self.assertTrue(all(c["capture"] and c["capture_stderr"] for c in reads.calls))
        self.assertEqual(len({c["name"] for c in reads.calls}), 4)
        self.assertNotIn(SECRET, json.dumps(self.receipt))
        self.assertNotIn("Server failure", json.dumps(self.receipt))
        self.assertEqual([r["http_status"] for r in self.receipt["github_source_reads"]
                          if r["category"] == "server_error"], [503, 502])

    def test_bare_server_diagnostic_reaches_verified_blob(self):
        failure = CommandExitError("blob", 1, b"gh: HTTP 503\n")
        reads = Reads(self.clock, [LISTING, failure, BODY])
        manifest = self.fetch(reads)
        self.assertEqual(manifest.digests(), {"SKILL.md": hashlib.sha256(BODY).hexdigest()})
        self.assertEqual((len(reads.calls), self.clock.sleeps), (3, [1]))
        self.assertEqual(self.receipt["github_source_reads"][1]["http_status"], 503)

    def test_dropped_connections_reach_verified_content(self):
        dropped = CommandExitError("tree", 1, f'Get "https://api.github.com/x?token={SECRET}": EOF\n'.encode())
        cut = CommandExitError("blob", 1, b"unexpected EOF\n")
        reads = Reads(self.clock, [dropped, LISTING, cut, BODY])
        self.assertEqual(self.fetch(reads).digests(), {"SKILL.md": hashlib.sha256(BODY).hexdigest()})
        self.assertEqual((len(reads.calls), self.clock.sleeps), (4, [1, 1]))
        rows = [row for row in self.receipt["github_source_reads"] if row["category"] == "connection_error"]
        self.assertEqual([(row["http_status"], row["retry"]) for row in rows], [(None, True)] * 2)
        self.assertNotIn(SECRET, json.dumps(self.receipt))

    def test_bare_server_exhaustion_preserves_last_error_and_bounds(self):
        for status in (500, 502, 503, 504):
            with self.subTest(status=status):
                self.setUp()
                failures = [CommandExitError("blob", 1, f"gh: HTTP {status}\n".encode())
                            for _ in range(3)]
                reads = Reads(self.clock, [LISTING, *failures])
                with self.assertRaises(CommandExitError) as caught:
                    self.fetch(reads)
                self.assertIs(caught.exception, failures[-1])
                self.assertEqual((len(reads.calls), self.clock.sleeps), (4, [1, 2]))
                rows = self.receipt["github_source_reads"][1:]
                self.assertEqual([r["attempt"] for r in rows], [1, 2, 3])
                self.assertTrue(all(r["category"] == "server_error" for r in rows))

    def test_bare_permanent_and_unrecognized_diagnostics_do_not_retry(self):
        samples = [f"gh: HTTP {status}\n".encode() for status in (400, 401, 403, 404, 422, 429)]
        samples += [b"gh: HTTP 503\nextra diagnostic\n", b"\x1b[31mgh: HTTP 503\n",
                    b"gh: HTTP 503\x1b[0m\n", b"gh: HTTP 503 HTTP 502\n", b"gh: HTTP503\n",
                    b"gh: HTTP 501\n", b"unexpected character '<' while parsing JSON\n"]
        failures = [CommandExitError("read", 1, raw) for raw in samples]
        failures.append(CommandExitError("read", -15, b"gh: HTTP 503\n"))
        for failure in failures:
            with self.subTest(diagnostic=failure.stderr, exit_code=failure.exit_code):
                self.setUp()
                reads = Reads(self.clock, [failure])
                with self.assertRaises(CommandExitError) as caught:
                    self.fetch(reads)
                self.assertIs(caught.exception, failure)
                self.assertEqual((len(reads.calls), self.clock.sleeps), (1, []))

    def test_each_allowlisted_server_status_exhausts_three_attempts(self):
        for status in (500, 502, 503, 504):
            with self.subTest(status=status):
                self.setUp()
                errors = [http_error(status, message=SECRET) for _ in range(3)]
                reads = Reads(self.clock, errors)
                with self.assertRaises(CommandExitError) as caught:
                    self.fetch(reads)
                self.assertIs(caught.exception, errors[-1])
                self.assertEqual((len(reads.calls), self.clock.sleeps), (3, [1, 2]))
                self.assertEqual([r["attempt"] for r in self.receipt["github_source_reads"]], [1, 2, 3])
                self.assertNotIn(SECRET, str(caught.exception) + repr(caught.exception) + json.dumps(self.receipt))

    def test_permanent_and_rate_limit_responses_are_single_attempt(self):
        cases = [http_error(s, message="Not Found" if s == 404 else "Request refused")
                 for s in (400, 401, 403, 404, 422, 429)]
        cases.append(http_error(503, message="API rate limit exceeded"))
        for failure in cases:
            with self.subTest(status=failure.stderr):
                self.setUp()
                reads = Reads(self.clock, [failure])
                with self.assertRaises(CommandExitError) as caught:
                    self.fetch(reads)
                self.assertIs(caught.exception, failure)
                self.assertEqual((len(reads.calls), self.clock.sleeps), (1, []))

    def test_unknown_ambiguous_and_nonpositive_exits_never_authorize_retry(self):
        samples = [b"HTTP 503", b"gh: Bad Gateway (HTTP 503)\nextra diagnostic\n",
                   b"\x1b[31mgh: Unavailable (HTTP 503)\n", b"gh: \xff (HTTP 503)\n",
                   b"gh: Unrecognized (HTTP 501)\n", b"gh: Retry-After: 60 (HTTP 503)\n",
                   b"gh: Ambiguous (HTTP 404) (HTTP 503)\n"]
        failures: list[BaseException] = [CommandExitError("read", 1, raw) for raw in samples]
        failures += [http_error(503, exit_code=-15), VerificationError("command_failed", "read"),
                     OSError("private storage failure")]
        for failure in failures:
            with self.subTest(kind=type(failure).__name__):
                self.setUp()
                reads = Reads(self.clock, [failure])
                with self.assertRaises(type(failure)) as caught:
                    self.fetch(reads)
                self.assertIs(caught.exception, failure)
                self.assertEqual((len(reads.calls), self.clock.sleeps), (1, []))

    def test_canonical_lifecycle_faults_propagate_once_unchanged(self):
        for reason in CommandFailure:
            for failure in (BoundedCommandError(reason), VerificationError(reason.value, "read")):
                with self.subTest(reason=reason, kind=type(failure).__name__):
                    self.setUp()
                    reads = Reads(self.clock, [failure])
                    with self.assertRaises(type(failure)) as caught:
                        self.fetch(reads)
                    self.assertIs(caught.exception, failure)
                    self.assertEqual((len(reads.calls), self.clock.sleeps), (1, []))

    def test_original_deadline_bounds_attempt_timeouts_and_backoff(self):
        first, second = http_error(503), http_error(504)
        reads = Reads(self.clock, [first, second], durations=[58.5, 0.4])
        with self.assertRaises(CommandExitError) as caught:
            self.fetch(reads)
        self.assertIs(caught.exception, second)
        self.assertEqual([c["timeout"] for c in reads.calls], [60, 0.5])
        self.assertEqual(self.clock.sleeps, [1])
        self.assertLess(self.clock.now, 60)

    def test_no_retry_launch_after_deadline_or_backoff_oversleep(self):
        for duration, oversleep in ((59, 0), (58, 2)):
            with self.subTest(duration=duration):
                self.setUp()
                self.clock.oversleep = oversleep
                failure = http_error(503)
                reads = Reads(self.clock, [failure], durations=[duration])
                with self.assertRaises(CommandExitError) as caught:
                    self.fetch(reads)
                self.assertIs(caught.exception, failure)
                self.assertEqual(len(reads.calls), 1)

    def test_each_blob_request_gets_its_own_original_deadline(self):
        reads = Reads(self.clock, [LISTING, BODY], durations=[59, 0])
        self.fetch(reads)
        self.assertEqual([c["timeout"] for c in reads.calls], [60, 60])

    def test_interrupted_backoff_propagates_without_a_second_child(self):
        failure = OSError("backoff interrupted")
        self.clock.failure = failure
        reads = Reads(self.clock, [http_error(503)])
        with self.assertRaises(OSError) as caught:
            self.fetch(reads)
        self.assertIs(caught.exception, failure)
        self.assertEqual(len(reads.calls), 1)
        self.assertFalse(self.receipt["github_source_reads"][0]["retry"])

    def test_non_commit_references_are_refused_before_any_request(self):
        for commit in ("main", "v1.2.3", "", "g" * 40, "a" * 39, "a" * 65):
            with self.subTest(commit=commit):
                reads = Reads(self.clock, [])
                with self.assertRaises(VerificationError) as caught:
                    source.fetch_skill_manifest(ConsumerPorts(reads, lambda _: None), self.receipt,
                                                "owner/repo", commit, {})
                self.assertEqual(caught.exception.code, "candidate_field_invalid")
                self.assertEqual(reads.calls, [])

    def test_the_latest_release_read_repeats_only_inside_its_own_time_limit(self):
        def latest(reads):
            with patch.object(source_retry, "monotonic", self.clock.monotonic), \
                    patch.object(source_retry, "sleep", self.clock.sleep):
                return latest_release.github_latest_tag(ConsumerPorts(reads, lambda _: None), self.receipt,
                                                        "owner/repo", {})

        reads = Reads(self.clock, [http_error(503), b"v1.2.3\n"], durations=[4])
        self.assertEqual(latest(reads), "v1.2.3")
        self.assertEqual([call["timeout"] for call in reads.calls], [30, 25])
        for failure, durations in ((http_error(404), []), (http_error(503), [30])):
            reads = Reads(self.clock, [failure], durations)
            with self.assertRaises(CommandExitError) as caught:
                latest(reads)
            self.assertIs(caught.exception, failure)
            self.assertEqual(len(reads.calls), 1)

    def test_negative_canonical_result_cannot_authorize_http_retry(self):
        result = BoundedCommandResult(-15, b"", b"gh: Unavailable (HTTP 503)\n")
        with patch.object(commands, "run_bounded_command", return_value=result) as child, \
                self.assertRaises(VerificationError) as caught:
            self.fetch(commands.command)
        self.assertIs(type(caught.exception), VerificationError)
        self.assertEqual((caught.exception.code, self.receipt["commands"][0]["exit_code"]),
                         ("command_failed", -15))
        child.assert_called_once()
        self.assertTrue(child.call_args.kwargs["capture_stderr"])

    def test_invalid_or_truncated_tree_never_retries(self):
        for listing in (b"truncated\ttrue\n", b"not a tree\n"):
            with self.subTest(listing=listing):
                self.setUp()
                reads = Reads(self.clock, [listing])
                with self.assertRaises(VerificationError):
                    self.fetch(reads)
                self.assertEqual(len(reads.calls), 1)
                self.assertEqual(self.clock.sleeps, [])

    def test_oversize_tree_entry_stops_before_blob_read(self):
        listing = LISTING.replace(f"\t{len(BODY)}\n".encode(), b"\t65537\n")
        reads = Reads(self.clock, [listing])
        with self.assertRaises(VerificationError) as caught:
            self.fetch(reads)
        self.assertEqual(caught.exception.code, "skill_file_too_large")
        self.assertEqual(len(reads.calls), 1)

    def test_bad_blob_hash_or_size_never_retries(self):
        for data in (b"!" * len(BODY), BODY[:-1], BODY + b"extra"):
            with self.subTest(size=len(data)):
                self.setUp()
                reads = Reads(self.clock, [LISTING, data])
                with self.assertRaises(VerificationError) as caught:
                    self.fetch(reads)
                self.assertEqual(caught.exception.code, "skill_blob_mismatch")
                self.assertEqual((len(reads.calls), self.clock.sleeps), (2, []))


_FAKE_GH = '''#!{python}
import json, os, sys
with open(os.environ["FIXTURE_LOG"], "a") as log:
    log.write(json.dumps({{"argv": sys.argv[1:]}}) + "\\n")
with open(os.environ["FIXTURE_LOG"]) as log:
    attempt = len(log.readlines())
mode = os.environ["FIXTURE_MODE"]
if mode == "overflow" or (mode == "bare" and attempt == 2) or (mode == "transient" and attempt == 1):
    if mode == "overflow":
        sys.stderr.write("x" * 65537)
    elif mode == "bare":
        sys.stderr.write("gh: HTTP 503\\n")
    else:
        sys.stderr.write("gh: Unavailable " + os.environ["GH_TOKEN"] + " (HTTP 503)\\n")
    sys.stderr.flush()
    sys.exit(1)
if "git/trees/" in " ".join(sys.argv):
    sys.stdout.buffer.write(bytes.fromhex(os.environ["FIXTURE_TREE"]))
else:
    sys.stdout.buffer.write(bytes.fromhex(os.environ["FIXTURE_BODY"]))
'''


class PublishedSourceChildTests(unittest.TestCase):
    def test_real_bounded_children_capture_stderr_and_preserve_size_faults(self):
        for mode, expected_calls in (("transient", 3), ("bare", 3), ("overflow", 1)):
            with self.subTest(mode=mode):
                tree = FixtureTree.open(prefix="published-source", label="published source fixture")
                self.addCleanup(tree.dispose)
                executable = tree.root / "gh"
                executable.write_text(_FAKE_GH.format(python=sys.executable))
                executable.chmod(0o755)
                log = tree.root / "children.jsonl"
                environment = {"PATH": str(tree.root), "FIXTURE_LOG": str(log), "FIXTURE_MODE": mode,
                               "FIXTURE_TREE": LISTING.hex(), "FIXTURE_BODY": BODY.hex(), "GH_TOKEN": SECRET}
                clock = Clock()
                run = commands.run_bounded_command

                def observed(*args, **kwargs):
                    return tree.observe_operation(lambda: run(*args, **kwargs))

                receipt: dict = {"commands": []}
                with patch.object(commands, "run_bounded_command", observed), \
                        patch.object(source_retry, "monotonic", clock.monotonic, create=True), \
                        patch.object(source_retry, "sleep", clock.sleep, create=True):
                    if mode in {"transient", "bare"}:
                        result = source.fetch_skill_manifest(ConsumerPorts(commands.command, lambda _: None),
                                                            receipt, "owner/repo", "a" * 40, environment)
                        self.assertEqual(result.digests(), {"SKILL.md": hashlib.sha256(BODY).hexdigest()})
                    else:
                        with self.assertRaises(VerificationError) as caught:
                            source.fetch_skill_manifest(ConsumerPorts(commands.command, lambda _: None),
                                                        receipt, "owner/repo", "a" * 40, environment)
                        self.assertIs(type(caught.exception), VerificationError)
                        self.assertEqual(caught.exception.code, "command_output_exceeded")
                children = [json.loads(row) for row in log.read_text().splitlines()]
                self.assertEqual(len(children), expected_calls)
                self.assertTrue(all(isinstance(row["exit_code"], int) for row in receipt["commands"]))
                self.assertIsNone(tree.unresolved)
                self.assertNotIn(SECRET, json.dumps(receipt))
                self.assertNotIn("Unavailable", json.dumps(receipt))
                self.assertTrue(tree.dispose())
                self.assertFalse(tree.root.exists())


if __name__ == "__main__":
    unittest.main()
