"""Observe every GitHub child through one owning fixture tree."""

import contextlib
import errno
from functools import partial
import io
import json
import os
import sys
import unittest
from unittest.mock import Mock, patch

from scripts.release_tests.release_fixture import FixtureTree
from scripts.acceptance.testing.resources import open_descriptors
from scripts.acceptance.processes.control import run as operations
from scripts.acceptance.evidence.byteio import write_all
from scripts.release_verification.transport import github
from scripts.release_verification.transport.github import GitHubClient


_FAKE_GH = """#!{python}
import json, os, signal, sys
argv = sys.argv[1:]
log = {{"argv": argv, "cwd": os.getcwd(), "pid": os.getpid(), "body": None}}
if "--input" in argv:
    with open(argv[argv.index("--input") + 1], "rb") as source:
        log["body"] = source.read().decode("ascii")
with open(os.environ["FIXTURE_LOG"], "w") as sink:
    json.dump(log, sink)
mode, total = os.environ["FIXTURE_MODE"], int(os.environ.get("FIXTURE_BYTES", "0"))
out = sys.stdout.buffer
drops = int(os.environ.get("FIXTURE_DROPS", "0"))
if drops:
    with open(os.environ["FIXTURE_LOG"] + ".attempts", "a") as attempts:
        attempts.write("x")
        attempt = attempts.tell()
    if attempt <= drops:
        out.write(os.environ.get("FIXTURE_BODY", "PK\\x03\\x04cut").encode())
        out.flush()
        sys.stderr.write(os.environ["FIXTURE_DIAGNOSTIC"])
        sys.exit(1)
if mode == "json":
    out.write(b'{{"ok":true}}')
elif mode == "bad-header":
    out.write(b"<html>not an archive</html>")
elif mode == "empty":
    pass
else:
    out.write(b"PK\\x03\\x04")
    block = bytes(range(256)) * 4096
    left = total - 4
    while left > 0:
        out.write(block[:left])
        left -= len(block)
    out.flush()
    if mode == "hang":
        signal.pause()
    if mode == "fail":
        sys.exit(3)
"""


def stalled_write(descriptor: int, data: bytes) -> None:
    """The shared writer over a descriptor that accepts no bytes."""
    with patch.object(os, "write", return_value=0):
        write_all(descriptor, data)


class ObservedGitHubClient(GitHubClient):
    """Every transport operation reports its failure to the one containing tree.

    The tree alone classifies closure (canonical unresolved ownership codes) and alone
    decides disposal, so no test decides for itself whether a failed download may be removed.
    """

    def __init__(self, receipt: dict, environment: dict[str, str], tree: FixtureTree):
        super().__init__(receipt, environment)
        self.tree = tree

    def json(self, *args, **kwargs):
        return self.tree.observe_operation(partial(super().json, *args, **kwargs))

    def json_body(self, *args, **kwargs):
        return self.tree.observe_operation(partial(super().json_body, *args, **kwargs))

    def bytes(self, *args, **kwargs):
        return self.tree.observe_operation(partial(super().bytes, *args, **kwargs))

    def artifact_archive(self, *args, **kwargs):
        return self.tree.observe_operation(partial(super().artifact_archive, *args, **kwargs))

    def raw_blob(self, *args, **kwargs):
        return self.tree.observe_operation(partial(super().raw_blob, *args, **kwargs))

    def download_artifact(self, *args, **kwargs):
        return self.tree.observe_operation(partial(super().download_artifact, *args, **kwargs))

    def release(self, *args, **kwargs):
        return self.tree.observe_operation(partial(super().release, *args, **kwargs))


class FakeGhCase(unittest.TestCase):
    """Real finite ``gh`` children found through PATH; no network, no shell."""

    def setUp(self):
        self.descriptors = open_descriptors()
        # The tree resolves its root: the transport rejects symlinked path components.
        self.tree = FixtureTree.open(prefix="github-transport-test",
                                     label="github transport test fixture")
        self.addCleanup(self.tree.dispose)
        self.root = self.tree.root
        bin_dir = self.root / "bin"
        bin_dir.mkdir()
        executable = bin_dir / "gh"
        executable.write_text(_FAKE_GH.format(python=sys.executable))
        executable.chmod(0o755)
        self.work = self.root / "work"
        self.work.mkdir()
        self.log_path = self.root / "invocation.json"
        self.receipt: dict = {"commands": []}

    def client(self, mode: str, **extra: str) -> ObservedGitHubClient:
        """A client observed by this case's tree, logging its invocation inside that tree."""
        environment = {"PATH": str(self.root / "bin"), "FIXTURE_LOG": str(self.log_path),
                       "FIXTURE_MODE": mode, "GH_TOKEN": "private-canary", **extra}
        return ObservedGitHubClient(self.receipt, environment, self.tree)

    def invocation(self) -> dict:
        return json.loads(self.log_path.read_text())

    def assert_child_closed(self):
        with self.assertRaises(ProcessLookupError):
            os.kill(self.invocation()["pid"], 0)

    def settle(self) -> tuple[bool, str]:
        """Dispose of the containing tree as the registered cleanup would.

        Returns (removed, stderr); every pin is consumed either way. Retained evidence is
        deleted only by an explicit ``remove_retained`` after the test's own oracle passes.
        """
        with contextlib.redirect_stderr(io.StringIO()) as stderr:
            removed = self.tree.dispose()
        self.assertEqual(open_descriptors(), self.descriptors)
        return removed, stderr.getvalue()

    @contextlib.contextmanager
    def no_launches(self):
        """Refuse every child launch at the canonical owner's boundary and record attempts."""
        refusal = AssertionError("no child may be launched by a synthetic fault")
        with patch.object(operations.subprocess, "Popen", Mock(side_effect=refusal)) as launches:
            yield launches

    def assert_no_secret(self, *values: object):
        for value in values:
            self.assertNotIn("private-canary", repr(value))

    @contextlib.contextmanager
    def closing_fault(self, owner=github):
        """Fail only the close of a descriptor ``owner`` created, after really closing it.

        ``owner`` is the module whose ``create_new_file`` opens the descriptor: the client
        for downloads, the filesystem owner for request bodies. Yields each such close
        attempt, counted before the real close; other descriptors are untouched.
        """
        real_create, real_close, created, attempts = owner.create_new_file, os.close, [], []

        def create(path, code, *, stage):
            created.append(real_create(path, code, stage=stage))
            return created[-1]

        def close(descriptor):
            if descriptor in created:
                attempts.append(descriptor)
            real_close(descriptor)
            if descriptor in created:
                raise OSError(errno.EIO, "private-close-detail")

        with patch.object(owner, "create_new_file", side_effect=create), \
                patch.object(owner.os, "close", side_effect=close):
            yield attempts
