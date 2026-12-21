"""Finite records shared by private supervisor shutdown and predecessor fixtures."""

from pathlib import Path

from scripts.acceptance.evidence import digests as evidence_digests
from scripts.acceptance.evidence import encoding as evidence_encoding
from scripts.acceptance.evidence import files as evidence_files
from scripts.acceptance.lifetime import identity as lifetime_identity


ROOT_ID = "a" * 32
TASK_ID = "b" * 32


def write_record(path, value):
    path.write_bytes(evidence_encoding.canonical_go_json(value))


class ManagedLifetimeFixture:
    """Write the durable ordinary-task records consumed by the shared oracle."""

    def __init__(self, parent):
        self.state = Path(parent) / "state"
        self.state.mkdir()
        write_record(self.state / "root.json", {
            "schema_version": 1, "root_id": ROOT_ID,
            "created_at": "2026-10-13T00:00:00Z",
        })
        self.task = self.state / "tasks" / TASK_ID
        self.task.mkdir(parents=True)

    def write_task(self, *, wait_result="success", include_wait=True,
                   termination_cause="completed", scope_empty=True,
                   outcome="committed", unlimited=False):
        task_path = self.task / "task.json"
        meta_path = self.task / "meta.json"
        write_record(task_path, {"task": "ordinary fixture"})
        write_record(meta_path, {"schema_version": 1, "runner_ownership": "managed"})
        write_record(self.task / "outcome.json", {"verdict": outcome})
        write_record(self.task / "queue-row.json", {
            "status": {outcome: {}}, "label": f"delegate:{ROOT_ID}:{TASK_ID}",
        })

        lifetime = self.task / "lifetime"
        lifetime.mkdir(exist_ok=True)
        owner_sha = lifetime_identity.ordinary_lifetime_owner_digest(
            evidence_files.digest(task_path), evidence_files.digest(meta_path))
        common = {"schema_version": 1, "root_id": ROOT_ID, "task_id": TASK_ID}
        budget = {"deadline": "", "unlimited": True} if unlimited else {"deadline": "2026-10-13T00:01:00Z"}
        write_record(lifetime / "intent.json", {
            **common, "owner_kind": "task", "owner_sha256": owner_sha,
            "scope_kind": "process-group", "assurance": "cooperative",
            "scope_plan": "fixture-plan", "boot_id": "fixture-boot",
            **budget,
            "created_at": "2026-10-13T00:00:04Z",
        })
        registration = {
            **common, "owner_kind": "task", "owner_sha256": owner_sha,
            "scope_kind": "process-group", "assurance": "cooperative",
            "scope_id": "fixture-scope", "boot_id": "fixture-boot",
            **budget,
            "created_at": "2026-10-13T00:00:05Z",
        }
        write_record(lifetime / "registration.json", registration)
        registration_sha = evidence_files.digest(lifetime / "registration.json")
        worker = {
            **common, "registration_sha256": registration_sha, "pid": 2001,
            "process_start": "fixture-worker", "boot_id": "fixture-boot",
            "started_at": "2026-10-13T00:00:06Z",
        }
        write_record(lifetime / "worker.json", worker)
        worker_sha = evidence_files.digest(lifetime / "worker.json")
        launch = {
            **common, "registration_sha256": registration_sha, "sequence": 1,
            "pid": 2002, "process_start": "fixture-provider",
            "started_at": "2026-10-13T00:00:07Z",
        }
        write_record(lifetime / "00000000000000000001.launch.json", launch)
        launch_set_sha = evidence_digests.sha(evidence_encoding.canonical_go_json([launch]))
        write_record(lifetime / "terminated.json", {
            **common, "registration_sha256": registration_sha, "launch_count": 1,
            "launch_set_sha256": launch_set_sha, "cause": termination_cause,
            "scope_empty": scope_empty, "observed_at": "2026-10-13T00:00:08Z",
        })
        wait_path = lifetime / "worker-wait.json"
        if include_wait:
            wait = {
                **common, "registration_sha256": registration_sha,
                "worker_sha256": worker_sha, "child_pid": 2001,
                "result": wait_result, "observed_at": "2026-10-13T00:00:09Z",
            }
            if wait_result == "success":
                wait["exit_code"] = 0
            elif wait_result == "exit-error":
                wait["exit_code"] = 17
            write_record(wait_path, wait)
        else:
            wait_path.unlink(missing_ok=True)

    def write_not_started(self):
        self.write_task(wait_result="not-started", include_wait=True)
        lifetime = self.task / "lifetime"
        (lifetime / "worker.json").unlink()
        (lifetime / "00000000000000000001.launch.json").unlink()
        registration_sha = evidence_files.digest(lifetime / "registration.json")
        write_record(lifetime / "terminated.json", {
            "schema_version": 1, "root_id": ROOT_ID, "task_id": TASK_ID,
            "registration_sha256": registration_sha, "launch_count": 0,
            "launch_set_sha256": evidence_digests.sha(
                evidence_encoding.canonical_go_json([])),
            "cause": "completed", "scope_empty": True,
            "observed_at": "2026-10-13T00:00:08Z",
        })
        write_record(lifetime / "worker-wait.json", {
            "schema_version": 1, "root_id": ROOT_ID, "task_id": TASK_ID,
            "registration_sha256": registration_sha, "child_pid": 0,
            "result": "not-started", "observed_at": "2026-10-13T00:00:09Z",
        })
