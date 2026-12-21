"""Produce observed lifetime recovery evidence under a controlled clock."""

from contextlib import contextmanager
import fcntl
import os
from pathlib import Path
import time
from unittest.mock import patch

from scripts.acceptance.evidence.encoding import canonical_go_json
from scripts.acceptance.evidence.files import digest
from scripts.acceptance.lifetime.identity import ordinary_lifetime_owner_digest
from scripts.acceptance.private_cli import supervisor as supervisor
from scripts.acceptance.private_cli.leases.tests.disposal import DisposalFixture
from scripts.acceptance.private_cli.leases.tests.disposal import ROOT_ID
from scripts.acceptance.private_cli.leases.tests.disposal import WITNESS_TIMEOUT_SECONDS


TASK_ID = "a" * 32
OTHER_TASK_ID = "d" * 32
BOOT_ID = "linux:12345678-1234-1234-1234-123456789abc"


def _write_record(path, value):
    path.write_bytes(canonical_go_json(value))


class SupervisorClock:
    """A monotonic-only clock bound in place of the supervisor module's ``time``; any other use fails loudly."""

    def __init__(self):
        self.now = 0.0

    def monotonic(self):
        return self.now


class ObservedReadinessFixture(DisposalFixture):
    """Real canonical records and real flocks; only the public status command and daemon edges are faked."""

    def setUp(self):
        super().setUp()
        _write_record(self.state / "root.json", {
            "schema_version": 1, "root_id": ROOT_ID, "created_at": "2026-10-13T00:00:00Z"})
        self.observed = []

    def intent_only_task(self, task_id=TASK_ID):
        """Publish the durable intent of a worker whose startup failed before registration."""
        task = self.state / "tasks" / task_id
        (task / "lifetime").mkdir(parents=True)
        _write_record(task / "task.json", {"task": "ordinary fixture"})
        _write_record(task / "meta.json", {"schema_version": 1, "runner_ownership": "managed"})
        _write_record(task / "lifetime" / "intent.json", {
            "schema_version": 1, "root_id": ROOT_ID, "task_id": task_id, "owner_kind": "task",
            "owner_sha256": ordinary_lifetime_owner_digest(digest(task / "task.json"), digest(task / "meta.json")),
            "scope_kind": "process-group", "assurance": "cooperative", "scope_plan": "fixture-plan",
            "boot_id": BOOT_ID, "deadline": "2026-10-13T00:01:00Z", "created_at": "2026-10-13T00:00:04Z",
        })

    def recover_absence(self, task_id):
        """What the production guardian publishes when a public observer recovers an unregistered lifetime."""
        lifetime = self.state / "tasks" / task_id / "lifetime"
        _write_record(lifetime / "worker-wait.json", {
            "schema_version": 1, "root_id": ROOT_ID, "task_id": task_id, "registration_sha256": "",
            "child_pid": 0, "result": "absent", "observed_at": "2026-10-13T00:00:09Z",
            "absence_proof": "unregistered-disposed", "observed_boot_id": BOOT_ID,
            "intent_sha256": digest(lifetime / "intent.json"),
        })

    def transition_held(self):
        descriptor = os.open(self.state / ".supervisor" / "transition.lock", os.O_RDWR)
        try:
            fcntl.flock(descriptor, fcntl.LOCK_SH | fcntl.LOCK_NB)
        except BlockingIOError:
            return True
        finally:
            os.close(descriptor)
        return False

    def observer(self, effect=None, root_id=ROOT_ID):
        def observe(task_id, deadline):
            self.observed.append((task_id, self.lease_held() or self.transition_held(), deadline > time.monotonic()))
            self.record("observe")
            if effect is not None:
                effect(task_id)
            return root_id
        return observe

    @contextmanager
    def daemon_edges(self):
        """Fake only the daemon evidence and native shutdown command; the closure oracle is real."""
        gone = iter([False, True, True])
        with patch.object(supervisor, "private_shutdown_evidence", return_value=(123, Path("/run/s"), (1, 2))), \
                patch.object(supervisor, "pueue_command", side_effect=lambda *_a, **_k: self.record("shutdown")), \
                patch.object(supervisor, "private_daemon_process_gone", side_effect=lambda *_a, **_k: next(gone)), \
                patch.object(supervisor, "private_shutdown_endpoint_closed", return_value=True):
            yield
        self.assertFalse(self.lease_held())
        self.assertFalse(self.transition_held())

    def observed_shutdown(self, observe, timeout=WITNESS_TIMEOUT_SECONDS, task_ids=(TASK_ID,)):
        return supervisor.shutdown_observed_private_supervisor(
            "client", self.state / ".supervisor" / "pueue.yml", {}, timeout=timeout,
            state=self.state, task_ids=task_ids, capture_root=None, observe=observe,
        )
