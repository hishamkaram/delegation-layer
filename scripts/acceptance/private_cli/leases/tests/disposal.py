"""Construct a private disposal fixture with identity-bound custody views."""

from contextlib import contextmanager
import fcntl
import os
from pathlib import Path
import tempfile
import threading
import unittest
import unittest.mock
from unittest.mock import patch

from scripts.acceptance.private_cli import configuration as private_cli_configuration
from scripts.acceptance.private_cli.noexec.tests.pool import canonical_pool_marker
from scripts.acceptance.private_cli.noexec.tests.pool import create_private_pool_directory
from scripts.acceptance.private_cli.noexec.tests.pool import write_pool_marker
from scripts.acceptance.private_cli import supervisor as supervisor


ROOT_ID = "b" * 32
POOL_ID = "c" * 64
# The native layout the fixture reads: an identity marker and per-owner views.
POOL_VIEWS = "views"
WITNESS_TIMEOUT_SECONDS = 10


def _closure(*pools):
    return {"root_id": ROOT_ID, "tasks": {
        "%032x" % index: {"registration": {"custody_placement": {
            "version": 1, "pool_root": str(pool), "pool_id": pool_id}}}
        for index, (pool, pool_id) in enumerate(pools)
    }, "inspections": {}}


class DisposalFixture(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="delegate-disposal-readiness-")
        self.addCleanup(temporary.cleanup)
        self.base = Path(temporary.name).resolve(strict=True)
        self.parent = self.base / "parent"
        self.root = self.parent / (private_cli_configuration.PRIVATE_ACCEPTANCE_PREFIX + "test")
        self.state = self.root / "state"
        (self.state / ".supervisor").mkdir(mode=0o700, parents=True)
        for name in ("transition.lock", "bootstrap.lock"):
            (self.state / ".supervisor" / name).touch(mode=0o600)
        self.events = []

    def pool(self, pool_root, pool_id=POOL_ID, owners=(), views=True):
        create_private_pool_directory(pool_root)
        write_pool_marker(pool_root, canonical_pool_marker(pool_id))
        (pool_root / "images").mkdir()
        if views:
            create_private_pool_directory(pool_root / POOL_VIEWS)
            for owner in owners:
                create_private_pool_directory(pool_root / POOL_VIEWS / owner)
        return pool_root

    def invalid_pools(self, parent):
        """Pools Go's ReleasePending refuses at the root, marker, views or an owner link, with each refusal."""
        duplicate = b'{"version":1,"version":1,"pool_id":"%s"}' % POOL_ID.encode()
        cases = (("duplicate-key", duplicate, 0o600, "not the canonical version 1 record"),
                 ("world-readable", canonical_pool_marker(POOL_ID), 0o644, "unsafe owner or mode"))
        pools = [(write_pool_marker(self.pool(parent / name), raw, mode).parent, message)
                 for name, raw, mode, message in cases]
        shared_root = self.pool(parent / "group-readable-root")
        shared_root.chmod(0o755)
        shared_views = self.pool(parent / "group-readable-views")
        (shared_views / POOL_VIEWS).chmod(0o755)
        file_owner = self.pool(parent / "file-owner")
        (file_owner / POOL_VIEWS / "owner").write_bytes(b"")
        symlinked_owner = self.pool(parent / "symlinked-owner")
        (symlinked_owner / POOL_VIEWS / "owner").symlink_to(
            create_private_pool_directory(parent / "owner-elsewhere"), target_is_directory=True)
        shared_owner = self.pool(parent / "group-readable-owner", owners=("owner",))
        (shared_owner / POOL_VIEWS / "owner").chmod(0o755)
        owner_fault = "custody pool view owner owner is not a private directory of this user"
        return pools + [
            (shared_root, "custody pool root is not a private directory of this user"),
            (shared_views, "custody pool views is not a private directory of this user"),
            (file_owner, owner_fault), (symlinked_owner, owner_fault), (shared_owner, owner_fault),
        ]

    def snapshot(self):
        return sorted((str(path.relative_to(self.root)), path.is_dir()) for path in self.root.rglob("*"))

    def lease_held(self):
        """Probe the real bootstrap lock from a separate open file: an exclusive holder blocks a shared try."""
        descriptor = os.open(self.state / ".supervisor" / "bootstrap.lock", os.O_RDWR)
        try:
            fcntl.flock(descriptor, fcntl.LOCK_SH | fcntl.LOCK_NB)
        except BlockingIOError:
            return True
        finally:
            os.close(descriptor)
        return False

    def record(self, name):
        self.events.append((name, self.lease_held()))

    @contextmanager
    def native_edges(self, closures):
        """Fake only the closure oracle, the daemon evidence and the native shutdown command."""
        replies = iter(closures)

        def closure(_state, _task_ids=()):
            self.record("closure")
            return next(replies)

        def command(*_args, **_kwargs):
            self.record("shutdown")

        def endpoint_closed(*_args):
            self.record("endpoint-closed")
            return True

        gone = iter([False, True, True])
        with patch.object(supervisor, "authorize_managed_lifetime_closure", side_effect=closure), \
                patch.object(supervisor, "private_shutdown_evidence", return_value=(123, Path("/run/s"), (1, 2))), \
                patch.object(supervisor, "pueue_command", side_effect=command), \
                patch.object(supervisor, "private_daemon_process_gone", side_effect=lambda *_a, **_k: next(gone)), \
                patch.object(supervisor, "private_shutdown_endpoint_closed", side_effect=endpoint_closed), \
                patch.object(supervisor, "pueue_snapshot") as snapshot:
            yield
        snapshot.assert_not_called()
        self.assertFalse(self.lease_held())

    def shutdown(self, timeout=WITNESS_TIMEOUT_SECONDS, env=None):
        return supervisor.shutdown_private_supervisor(
            "client", self.state / ".supervisor" / "pueue.yml", env or {}, timeout=timeout,
            state=self.state, capture_root=None,
        )

    def bootstrap_maintenance(self, action):
        """Model bootstrap maintenance: it releases views only under a shared bootstrap lock."""
        descriptor = os.open(self.state / ".supervisor" / "bootstrap.lock", os.O_RDWR)

        def run():
            try:
                fcntl.flock(descriptor, fcntl.LOCK_SH)
                self.events.append(("maintenance", False))
                action()
                fcntl.flock(descriptor, fcntl.LOCK_UN)
            finally:
                os.close(descriptor)

        worker = threading.Thread(target=run, daemon=True)
        self.addCleanup(worker.join, WITNESS_TIMEOUT_SECONDS)
        return worker
