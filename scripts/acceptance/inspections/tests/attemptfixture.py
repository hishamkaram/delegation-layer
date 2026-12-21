"""Construct task, inspection, queue and workspace evidence in a private root."""

from __future__ import annotations
from pathlib import Path
import shlex
import tempfile
import unittest

from scripts.acceptance.evidence import digests as evidence_digests
from scripts.acceptance.evidence import encoding as evidence_encoding
from scripts.acceptance.inspections import binding as inspections_binding
from scripts.acceptance.supervisor import configuration as supervisor_configuration
from scripts.acceptance.tasks import specification as tasks_specification
from scripts.acceptance.workspaces.admission import evidence as workspaces_admission_evidence
from scripts.acceptance.workspaces import specification as workspaces_specification
from scripts.acceptance.inspections.tests import fixtures as inspection_fixtures
from scripts.acceptance.inspections.tests.fixtures import FixtureProcesses
from scripts.acceptance.testing.record_fixtures import object_at
from scripts.acceptance.tasks.operations import NativeTaskOps
from scripts.acceptance.inspections.binding import _inspection_group
from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.evidence.files import write_json


ROOT = "a" * 32
TASK = "b" * 32
WORKSPACE = "c" * 32
INITIAL_REQUEST = "d" * 64
REPLAY_REQUEST = "e" * 64


class AttemptFixture(unittest.TestCase):
    def setUp(self):
        temporary = self.enterContext(tempfile.TemporaryDirectory(prefix="admission-attempt-oracle-"))
        base = Path(temporary).resolve(strict=True)
        self.base = base
        self.state = base / "state"
        self.state_parent = base / "state-parent"
        self.state.mkdir(mode=0o700)
        self.state_parent.mkdir(mode=0o700)
        write_json(self.state / "root.json", {
            "schema_version": 1,
            "root_id": ROOT,
            "created_at": "2026-09-15T00:00:00Z",
        })
        self.runner = base / "delegate-run"
        self.pueue = base / "pueue"
        self.config = base / "pueue.yml"
        self.runner.write_bytes(b"runner")
        self.pueue.write_bytes(b"pueue")
        self.config.write_bytes(b"config")
        self.runner.chmod(0o700)
        self.pueue.chmod(0o700)
        self.config.chmod(0o600)

    @staticmethod
    def task_record(reservation: int = 1, request_sha256: str = INITIAL_REQUEST,
                    workspace: str = WORKSPACE, budget_nanos: int = 1) -> dict[str, object]:
        return {
            "schema_version": 1,
            "root_id": ROOT,
            "task_id": TASK,
            "provider": "fixture:test",
            "mode": "read-only",
            "canonical_cwd": "/workspace",
            "requested_config": {},
            "budget_nanos": budget_nanos,
            "brief_sha256": "0" * 64,
            "brief_length": 1,
            "workspace": {
                "id": workspace,
                "reservation": reservation,
                "request_sha256": request_sha256,
                "budget_nanos": budget_nanos,
            },
        }

    def write_workspace(self, sequence: int = 1, request_sha256: str = INITIAL_REQUEST,
                        closure: str | None = None, reservation_subject: dict[str, object] | None = None,
                        workspace: str = WORKSPACE) -> None:
        directory = self.state / "workspaces" / workspace
        directory.mkdir(mode=0o700, parents=True, exist_ok=True)
        request = {
            "schema_version": 1,
            "root_id": ROOT,
            "workspace_id": workspace,
            "task_id": "f" * 32,
            "request_sha256": INITIAL_REQUEST,
            "source_cwd": "/workspace",
            "base_ref": "main",
            "container": "/workspace/container",
            "budget_nanos": 1,
        }
        (directory / "request.json").write_bytes(
            workspaces_specification._canonical_workspace_resource_request_bytes(
                request, ROOT, workspace, "workspace request"))
        subject = reservation_subject or {
            "kind": "admission", "id": TASK, "sha256": request_sha256,
        }
        reservation = {
            "schema_version": 1,
            "workspace_id": workspace,
            "sequence": sequence,
            "subject": subject,
        }
        (directory / f"use-{sequence:020d}.json").write_bytes(
            evidence_encoding.canonical_go_json(reservation))
        closure_path = directory / f"use-{sequence:020d}-closed.json"
        if closure is not None:
            closed = {
                "schema_version": 1,
                "workspace_id": workspace,
                "sequence": sequence,
                "disposition": closure,
            }
            closure_path.write_bytes(evidence_encoding.canonical_go_json(closed))
        elif closure_path.exists():
            closure_path.unlink()

    def inspection_request(self, task_record: dict[str, object], operation_id: str | None) -> dict[str, object]:
        request = {
            "schema_version": 1,
            "root_id": ROOT,
            "task_id": TASK,
            "task": task_record,
            "task_sha256": evidence_digests.sha(tasks_specification._canonical_task_bytes(task_record)),
            "binding": {},
            "group": _inspection_group(ROOT),
            "label": _inspection_group(ROOT) + "-" + (operation_id or TASK),
            "created_at": "2026-09-15T00:00:00Z",
            "deadline": "2026-09-15T00:00:20Z",
        }
        if operation_id is not None:
            request["operation_id"] = operation_id
        return request

    def inspection_binding(self, config: Path | None = None,
                           concurrent: bool = False) -> dict[str, object]:
        config = config or self.config
        return {
            "definition_revision": (
                "runtime-capability-v1" if concurrent else "inspection-v1"),
            "definition_sha256": "1" * 64,
            "helper_executable": str(self.base / "helper"),
            "worker_executable": str(self.runner),
            "executable_identity": "installed-path-v1",
            "supervisor": supervisor_configuration.supervisor_binding(
                self.pueue, config, config.parent,
                evidence_digests.sha(config.read_bytes()), "pueue fixture"),
            **({"capability_sha256": "3" * 64,
                "runner_ownership": "managed",
                "worker_exit_proof": "guardian-wait-v1"} if concurrent else {}),
        }

    def write_inspection(self, task_record: dict[str, object],
                         operation_id: str, binding: dict[str, object],
                         include_scheduling: bool = True) -> Path:
        directory = self.state / "inspections" / operation_id
        directory.mkdir(mode=0o700, parents=True, exist_ok=True)
        request = self.inspection_request(task_record, operation_id)
        request["binding"] = binding
        request["group"] = ("default" if binding["definition_revision"] ==
                            "runtime-capability-v1" else _inspection_group(ROOT))
        request["label"] = inspections_binding._inspection_label(ROOT, operation_id)
        write_json(directory / "request.json", request)
        if include_scheduling:
            request_sha = evidence_digests.sha((directory / "request.json").read_bytes())
            write_json(directory / "receipt.json", {
                "schema_version": 1, "request_sha256": request_sha,
                "numeric_task_id": 42,
            })
            write_json(directory / "submission.json", {
                "schema_version": 1, "request_sha256": request_sha,
                "created_at": "2026-09-15T00:00:01Z",
            })
        return directory

    def write_durable_ordinary(self, task_record: dict[str, object],
                               binding: dict[str, object], numeric: int = 7) -> Path:
        directory = self.state / "tasks" / TASK
        directory.mkdir(mode=0o700, parents=True, exist_ok=True)
        brief = b"x"
        task_record["brief_sha256"] = evidence_digests.sha(brief)
        (directory / "task.json").write_bytes(tasks_specification._canonical_task_bytes(task_record))
        (directory / "brief.md").write_bytes(brief)
        spec_sha = evidence_digests.sha((directory / "task.json").read_bytes())
        meta = {
            "schema_version": 1, "root_id": ROOT, "task_id": TASK,
            "spec_sha256": spec_sha,
            "requested_config": task_record["requested_config"],
            "effective_config": {
                "containment": "fixture-local", "approval": "never",
                "digest": "4" * 64,
            },
            "containment": "fixture-local", "approval": "never",
            "provider_executable": str(self.base / "provider"),
            "provider_version": "fixture-v1",
            "publisher_build": "fixture-build", "publisher_version": "1",
            "predicate": {
                "adapter": task_record["provider"], "mode": task_record["mode"],
                "version": "fixture-v1", "sha256": "5" * 64,
            },
            "supervisor_config": binding["supervisor"],
            "created_at": "2026-09-15T00:00:02Z",
        }
        write_json(directory / "meta.json", meta)
        meta_sha = evidence_digests.sha((directory / "meta.json").read_bytes())
        label = f"delegate:{ROOT}:{TASK}"
        write_json(directory / "submit.json", {
            "schema_version": 1, "root_id": ROOT, "task_id": TASK,
            "spec_sha256": spec_sha, "meta_sha256": meta_sha, "label": label,
            "supervisor": binding["supervisor"],
            "created_at": "2026-09-15T00:00:03Z",
        })
        write_json(directory / "supervisor.ref.json", {
            "schema_version": 1, "root_id": ROOT, "task_id": TASK,
            "spec_sha256": spec_sha, "meta_sha256": meta_sha,
            "numeric_task_id": numeric, "label": label,
            **object_at(binding, "supervisor"),
        })
        return directory

    def queue_ops(self, binding: dict[str, object]) -> NativeTaskOps:
        ops = NativeTaskOps(
            FixtureProcesses(), self.state_parent / "delegate", self.runner, self.pueue,
            self.state_parent, self.state, self.state_parent)
        config_path = object_at(binding, "supervisor")["config_path"]
        if not isinstance(config_path, str):
            raise AssertionError("fixture supervisor config path is not text")
        ops.bind_supervisor(Path(config_path))
        ops.tasks = {"fresh": TASK}
        ops.labels = {"fresh": f"delegate:{ROOT}:{TASK}"}
        ops.numbers = {"fresh": 7}
        ops.expected_results = {"fresh": "Success"}
        ops.dispatch_attempts = {TASK}
        ops.inspection_attempts = {TASK}
        ops.inspection_bindings = {TASK: binding}
        return ops

    def queue_status(self, ops: NativeTaskOps, include_inspection: bool = False,
                     inspection_group: str | None = None,
                     inspection_operation: str | None = None) -> dict[str, object]:
        ordinary_label = f"delegate:{ROOT}:{TASK}"
        ordinary_argv = shlex.join([str(self.runner), "--root", str(self.state), TASK])
        rows: dict[str, object] = {
            "7": {
                "id": 7, "label": ordinary_label,
                "group": "default", "original_command": ordinary_argv,
                "command": ordinary_argv, "path": str(self.state),
                "status": {"Done": {"result": "Success"}},
            },
        }
        groups: dict[str, object] = {
            "default": {"status": "Running", "parallel_tasks": 1},
            _inspection_group(ROOT): {"status": "Running", "parallel_tasks": 1},
        }
        if inspection_group == "default":
            groups["default"] = {"status": "Running", "parallel_tasks": 0}
            groups.pop(_inspection_group(ROOT), None)
        if include_inspection:
            require_operation = inspection_operation
            self.assertIsNotNone(require_operation)
            if require_operation is None:
                raise AssertionError("inspection operation is absent")
            label = inspections_binding._inspection_label(ROOT, require_operation)
            argv = shlex.join([
                str(self.runner), "--inspection", "--guardian", "--supervised",
                "--root", str(self.state), require_operation,
            ])
            rows["42"] = {
                "id": 42, "label": label, "group": inspection_group,
                "original_command": argv, "command": argv,
                "path": str(self.state_parent),
                "status": {"Done": {"result": "Success"}},
            }
        return {"tasks": rows, "groups": groups}

    @staticmethod
    def rewrite_lifetime_identity(directory: Path, operation_id: str) -> None:
        for path in directory.glob("lifetime-*.json"):
            record = read_json(path)
            record["task_id"] = operation_id
            path.write_bytes(evidence_encoding.canonical_go_json(record))
        registration_path = directory / "lifetime-registration.json"
        read_json(registration_path)
        registration_sha = evidence_digests.sha(registration_path.read_bytes())
        worker_path = directory / "lifetime-worker.json"
        worker = read_json(worker_path)
        worker["registration_sha256"] = registration_sha
        worker_path.write_bytes(evidence_encoding.canonical_go_json(worker))
        worker_sha = evidence_digests.sha(worker_path.read_bytes())
        launch_paths = sorted(directory.glob("lifetime-launch-*.json"))
        launches = []
        for path in launch_paths:
            launch = read_json(path)
            launch["registration_sha256"] = registration_sha
            path.write_bytes(evidence_encoding.canonical_go_json(launch))
            canonical_launch = {
                "schema_version": launch["schema_version"],
                "root_id": launch["root_id"],
                "task_id": launch["task_id"],
                "registration_sha256": launch["registration_sha256"],
                "sequence": launch["sequence"],
                "pid": launch["pid"],
                "process_start": launch["process_start"],
            }
            if launch.get("pgid", 0) != 0:
                canonical_launch["pgid"] = launch["pgid"]
            canonical_launch["started_at"] = launch["started_at"]
            launches.append(canonical_launch)
        termination_path = directory / "lifetime-termination.json"
        termination = read_json(termination_path)
        termination["registration_sha256"] = registration_sha
        termination["launch_set_sha256"] = evidence_digests.sha(
            evidence_encoding.canonical_go_json(launches))
        termination_path.write_bytes(evidence_encoding.canonical_go_json(termination))
        wait_path = directory / "lifetime-worker-wait.json"
        wait = read_json(wait_path)
        wait["registration_sha256"] = registration_sha
        wait["worker_sha256"] = worker_sha
        wait_path.write_bytes(evidence_encoding.canonical_go_json(wait))

    @staticmethod
    def write_unlaunched_fence(directory: Path, operation_id: str) -> None:
        fence = {
            "schema_version": 1, "root_id": ROOT,
            "task_id": operation_id, "owner_kind": "inspection",
            "owner_sha256": evidence_digests.sha(
                (directory / "request.json").read_bytes()),
            "deadline": "2026-09-15T00:00:20Z",
            "cause": "deadline-expired",
            "observed_at": "2026-09-15T00:00:21Z",
        }
        (directory / "lifetime-unlaunched.json").write_bytes(
            evidence_encoding.canonical_go_json(fence))

    def managed_history(self) -> tuple[dict[str, object], Path, NativeTaskOps]:
        supervisor = self.state / ".supervisor"
        supervisor.mkdir(mode=0o700)
        config = supervisor / "pueue.yml"
        config.write_bytes(b"private config")
        config.chmod(0o600)
        binding = self.inspection_binding(config, concurrent=True)
        old = self.task_record(reservation=1)
        old["brief_sha256"] = evidence_digests.sha(b"x")
        self.write_workspace(sequence=1, closure="aborted-not-launched")
        attempt = workspaces_admission_evidence._workspace_admission_attempt(
            self.state, ROOT, old, "historical admission")
        directory = self.write_inspection(old, attempt["operation_id"], binding)
        current = self.task_record(reservation=2)
        self.write_workspace(sequence=2, closure="operation-completed")
        self.write_durable_ordinary(current, binding)
        return binding, directory, self.queue_ops(binding)

    def write_helper_result(self, directory: Path, reason: str | None) -> None:
        request = read_json(directory / "request.json")
        request_sha = evidence_digests.sha((directory / "request.json").read_bytes())
        write_json(directory / "start.json", {
            "schema_version": 1, "request_sha256": request_sha,
            "created_at": "2026-09-15T00:00:02Z",
        })
        if reason is not None:
            write_json(directory / "result.json", {
                "schema_version": 1, "request_sha256": request_sha,
                "reason": reason, "facts": {"eligible": True} if reason == "eligible" else {},
            })
            write_json(directory / "completion.json", {
                "schema_version": 1, "request_sha256": request_sha,
                "result_sha256": evidence_digests.sha((directory / "result.json").read_bytes()),
                "completed_at": "2026-09-15T00:00:08Z",
                "native_exit": "successful-exit" if reason == "eligible" else "unavailable",
            })
        inspection_fixtures.InspectionFixture.managed_inspection_lifetime(
            directory, request, request_sha, reason or "unavailable")
        self.rewrite_lifetime_identity(directory, directory.name)

    @staticmethod
    def replace_request_fixture(directory: Path, request: dict[str, object]) -> None:
        request_bytes = evidence_encoding.canonical_go_json(request)
        (directory / "request.json").write_bytes(request_bytes)
        for name in ("submission.json", "receipt.json"):
            path = directory / name
            if path.exists():
                record = read_json(path)
                record["request_sha256"] = evidence_digests.sha(request_bytes)
                path.write_bytes(evidence_encoding.canonical_go_json(record))
