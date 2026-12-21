"""Lifetime record fields keep Go's DecodeStrict and record-validator semantics.

Go decodes `int` fields as int64, rejects an explicit JSON null for every
present field and accepts omission only for omitempty fields. The worker Wait
rules mirror task.ValidateLifetimeWorkerWaitRecord and the workerless
completion rule in task/lifetime_completion.go.
"""

from pathlib import Path
import tempfile
import unittest

from scripts.acceptance.evidence.files import write_json
from scripts.acceptance.evidence.timestamps import _canonical_timestamp
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.lifetime.absence_policy import _validate_lifetime_absence_completion
from scripts.acceptance.lifetime.evidence import _read_lifetime_launches
from scripts.acceptance.lifetime.evidence import _read_lifetime_worker
from scripts.acceptance.lifetime.identity import _lifetime_record_name
from scripts.acceptance.lifetime.policy import _validate_lifetime_wait


ROOT = "a" * 32
TASK = "b" * 32
REGISTRATION = "c" * 64
WORKER_DIGEST = "d" * 64
STARTED = "2026-12-14T00:00:00Z"
OBSERVED = "2026-12-14T00:00:01Z"
BOOT = "linux:01234567-89ab-cdef-0123-456789abcdef"
OTHER_BOOT = "linux:fedcba98-7654-3210-fedc-ba9876543210"
INT64_MAX = (1 << 63) - 1
INT64_MIN = -(1 << 63)
OMIT = object()


def _wait(result: str, *, child_pid: object = 0, exit_code: object = OMIT,
          worker_sha256: object = OMIT) -> dict[str, object]:
    wait: dict[str, object] = {
        "schema_version": 1, "root_id": ROOT, "task_id": TASK,
        "registration_sha256": REGISTRATION, "child_pid": child_pid,
        "result": result, "observed_at": OBSERVED,
    }
    if exit_code is not OMIT:
        wait["exit_code"] = exit_code
    if worker_sha256 is not OMIT:
        wait["worker_sha256"] = worker_sha256
    return wait


def _launch(**fields: object) -> dict[str, object]:
    launch: dict[str, object] = {
        "schema_version": 1, "root_id": ROOT, "task_id": TASK,
        "registration_sha256": REGISTRATION, "sequence": 1, "pid": 4242,
        "process_start": "start-token", "started_at": STARTED,
    }
    for name, value in fields.items():
        if value is OMIT:
            launch.pop(name, None)
        else:
            launch[name] = value
    return launch


class WorkerWaitRecordTests(unittest.TestCase):
    def validate(self, wait: dict[str, object], *, worker: dict[str, object] | None = None,
                 launches: list[dict[str, object]] | None = None, assurance: str = "cooperative") -> None:
        _validate_lifetime_wait(
            assurance=assurance, evidence="ordinary task",
            launches=launches or [],
            recovered=False, registration_digest=REGISTRATION, root=ROOT, task=TASK,
            wait=wait, worker=worker, worker_digest=WORKER_DIGEST if worker is not None else "",
            worker_started=_canonical_timestamp(STARTED, "started"))

    def bound_worker(self, pid: int) -> dict[str, object]:
        return {"pid": pid}

    def test_valid_waits_are_accepted(self):
        cases = {
            "success": (_wait("success", child_pid=7, exit_code=0, worker_sha256=WORKER_DIGEST), 7),
            "negative exit-error": (
                _wait("exit-error", child_pid=7, exit_code=-1, worker_sha256=WORKER_DIGEST), 7),
            "int64 minimum exit-error": (
                _wait("exit-error", child_pid=7, exit_code=INT64_MIN, worker_sha256=WORKER_DIGEST), 7),
            "int64 maximum exit-error": (
                _wait("exit-error", child_pid=7, exit_code=INT64_MAX, worker_sha256=WORKER_DIGEST), 7),
            "wait-error without exit code": (_wait("wait-error", child_pid=7, worker_sha256=WORKER_DIGEST), 7),
            "wait-error with exit code": (
                _wait("wait-error", child_pid=7, exit_code=3, worker_sha256=WORKER_DIGEST), 7),
            "int64 maximum child pid": (
                _wait("success", child_pid=INT64_MAX, exit_code=0, worker_sha256=WORKER_DIGEST), INT64_MAX),
        }
        for label, (wait, pid) in cases.items():
            with self.subTest(case=label):
                self.validate(wait, worker=self.bound_worker(pid))

    def test_valid_workerless_waits_are_accepted(self):
        self.validate(_wait("not-started"))
        self.validate(_wait("exit-error", child_pid=INT64_MAX, exit_code=1))
        self.validate(_wait("exit-error", child_pid=7, exit_code=1), launches=[_launch()], assurance="exact")

    def test_invalid_waits_are_refused(self):
        cases = {
            "child pid above int64": (
                _wait("success", child_pid=INT64_MAX + 1, exit_code=0, worker_sha256=WORKER_DIGEST),
                INT64_MAX + 1),
            "exit code above int64": (
                _wait("exit-error", child_pid=7, exit_code=INT64_MAX + 1, worker_sha256=WORKER_DIGEST), 7),
            "exit code below int64": (
                _wait("exit-error", child_pid=7, exit_code=INT64_MIN - 1, worker_sha256=WORKER_DIGEST), 7),
            "boolean child pid": (
                _wait("success", child_pid=True, exit_code=0, worker_sha256=WORKER_DIGEST), 1),
            "boolean exit code": (
                _wait("exit-error", child_pid=7, exit_code=True, worker_sha256=WORKER_DIGEST), 7),
            "null exit code on wait-error": (
                _wait("wait-error", child_pid=7, exit_code=None, worker_sha256=WORKER_DIGEST), 7),
            "null worker digest": (
                _wait("success", child_pid=7, exit_code=0, worker_sha256=None), 7),
            "success without exit code": (_wait("success", child_pid=7, worker_sha256=WORKER_DIGEST), 7),
        }
        for label, (wait, pid) in cases.items():
            with self.subTest(case=label):
                with self.assertRaises(AcceptanceFailure):
                    self.validate(wait, worker=self.bound_worker(pid))

    def test_invalid_workerless_waits_are_refused(self):
        cases = {
            "not-started with null exit code": (_wait("not-started", exit_code=None), [], "exact"),
            "not-started with exit code": (_wait("not-started", exit_code=0), [], "exact"),
            "not-started with empty worker digest": (_wait("not-started", worker_sha256=""), [], "exact"),
            "not-started with a child pid": (_wait("not-started", child_pid=7), [], "exact"),
            "not-started with an exact-scope launch": (_wait("not-started"), [_launch()], "exact"),
            "not-started with a cooperative launch": (_wait("not-started"), [_launch()], "cooperative"),
            "unbound with null exit code": (_wait("wait-error", child_pid=7, exit_code=None), [], "exact"),
            "unbound child pid above int64": (
                _wait("exit-error", child_pid=INT64_MAX + 1, exit_code=1), [], "exact"),
            "unbound with empty worker digest": (
                _wait("exit-error", child_pid=7, exit_code=1, worker_sha256=""), [], "exact"),
        }
        for label, (wait, launches, assurance) in cases.items():
            with self.subTest(case=label):
                with self.assertRaises(AcceptanceFailure):
                    self.validate(wait, launches=launches, assurance=assurance)

    def test_native_wait_carries_no_absence_fields(self) -> None:
        # Go omits these empty fields; written out, empty or not, they are
        # evidence Go never wrote for a native Wait.
        worker = self.bound_worker(7)
        self.validate(_wait("exit-error", child_pid=7, exit_code=1, worker_sha256=WORKER_DIGEST), worker=worker)
        for key in ("intent_sha256", "absence_proof", "observed_boot_id"):
            for value in ("", "x"):
                with self.subTest(field=key, value=value):
                    wait = _wait("exit-error", child_pid=7, exit_code=1, worker_sha256=WORKER_DIGEST)
                    wait[key] = value
                    with self.assertRaises(AcceptanceFailure):
                        self.validate(wait, worker=worker)

    def test_workerless_wait_omits_its_worker_digest(self) -> None:
        # Go omits an empty worker digest; a written-out one is evidence Go
        # never wrote.
        for label, wait in {
            "not-started": _wait("not-started", worker_sha256=""),
            "unbound": _wait("exit-error", child_pid=7, exit_code=1, worker_sha256=""),
        }.items():
            with self.subTest(case=label):
                with self.assertRaises(AcceptanceFailure):
                    self.validate(wait, assurance="exact")


class WorkerAndLaunchRecordTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="delegate-lifetime-bounds-")
        self.addCleanup(temporary.cleanup)
        self.directory = Path(temporary.name)
        self.registration_created = _canonical_timestamp(STARTED, "registration")

    def read_worker(self, pid: object) -> None:
        path = self.directory / "worker.json"
        worker = {
            "schema_version": 1, "root_id": ROOT, "task_id": TASK,
            "registration_sha256": REGISTRATION, "pid": pid, "process_start": "start-token",
            "boot_id": BOOT, "started_at": STARTED,
        }
        write_json(path, worker, replace=True)
        _read_lifetime_worker(
            evidence="ordinary task", recovered=False, registration={"boot_id": BOOT},
            registration_created=self.registration_created, registration_digest=REGISTRATION,
            root=ROOT, task=TASK, worker=worker, worker_path=path)

    def read_launch(self, launch: dict[str, object], *, owner_kind: str = "task") -> None:
        for stale in self.directory.glob("*launch*"):
            stale.unlink()
        write_json(self.directory / _lifetime_record_name(owner_kind, "launch", 1), launch, replace=True)
        _read_lifetime_launches(
            directory=self.directory, evidence="ordinary task", owner_kind=owner_kind, recovered=False,
            registration_created=self.registration_created, registration_digest=REGISTRATION,
            root=ROOT, task=TASK, window_deadline=None)

    def test_worker_pid_is_a_positive_go_int(self):
        self.read_worker(INT64_MAX)
        for pid in (INT64_MAX + 1, True, None, 0):
            with self.subTest(pid=pid):
                with self.assertRaises(AcceptanceFailure):
                    self.read_worker(pid)

    def test_launch_pid_and_pgid_are_go_ints(self):
        self.read_launch(_launch(pid=INT64_MAX, pgid=INT64_MAX))
        self.read_launch(_launch(pgid=OMIT))
        cases = {
            "pid above int64": _launch(pid=INT64_MAX + 1),
            "pgid above int64": _launch(pgid=INT64_MAX + 1),
            "null pid": _launch(pid=None),
            "null pgid": _launch(pgid=None),
            "boolean pgid": _launch(pgid=True),
            "negative pgid": _launch(pgid=-1),
        }
        for label, launch in cases.items():
            with self.subTest(case=label):
                with self.assertRaises(AcceptanceFailure):
                    self.read_launch(launch)

    def test_launch_zero_pgid_is_omitted(self):
        # Go omits a zero pgid for every owner store.
        for owner_kind in ("task", "workspace"):
            with self.subTest(owner=owner_kind):
                self.read_launch(_launch(pgid=OMIT), owner_kind=owner_kind)
                with self.assertRaises(AcceptanceFailure):
                    self.read_launch(_launch(pgid=0), owner_kind=owner_kind)


class AbsenceRecordTests(unittest.TestCase):
    def validate(self, changes: dict[str, object] | None = None, *, workerless: bool = False) -> None:
        fields = changes or {}
        wait: dict[str, object] = {
            "schema_version": 1, "root_id": ROOT, "task_id": TASK,
            "registration_sha256": REGISTRATION, "worker_sha256": WORKER_DIGEST,
            "child_pid": INT64_MAX, "result": "absent", "observed_at": OBSERVED,
            "absence_proof": "exact-worker", "observed_boot_id": BOOT,
        }
        if workerless:
            del wait["worker_sha256"]
            wait.update(child_pid=0, absence_proof="previous-boot", observed_boot_id=OTHER_BOOT)
        wait.update({key: value for key, value in fields.items() if value is not OMIT})
        for key in [key for key, value in fields.items() if value is OMIT]:
            wait.pop(key, None)
        _validate_lifetime_absence_completion(
            wait=wait, root=ROOT, task=TASK, recorded_boot=BOOT,
            registration_digest=REGISTRATION, intent_digest="",
            worker=None if workerless else {"pid": wait["child_pid"]},
            worker_digest="" if workerless else WORKER_DIGEST,
            termination={"cause": "completed"})

    def test_absence_child_pid_is_a_go_int(self):
        self.validate()
        for child_pid in (INT64_MAX + 1, True, None):
            with self.subTest(child_pid=child_pid):
                with self.assertRaises(AcceptanceFailure):
                    self.validate({"child_pid": child_pid})

    def test_absence_omits_empty_digests(self):
        self.validate(workerless=True)
        with self.subTest(case="empty intent digest"):
            with self.assertRaises(AcceptanceFailure):
                self.validate({"intent_sha256": ""})
        with self.subTest(case="empty worker digest"):
            with self.assertRaises(AcceptanceFailure):
                self.validate({"worker_sha256": ""}, workerless=True)

    def test_absence_rejects_null_optional_digests(self):
        for field in ("worker_sha256", "intent_sha256"):
            with self.subTest(field=field):
                with self.assertRaises(AcceptanceFailure):
                    self.validate({field: None})


if __name__ == "__main__":
    unittest.main()
