"""Check checkpoint journal closure against durable lifetime evidence."""

from __future__ import annotations
import fcntl
from pathlib import Path
import shutil
import tempfile
import unittest
from typing import NotRequired, TypedDict

from scripts.acceptance.testing.record_fixtures import object_at
from scripts.acceptance.evidence.digests import sha
from scripts.acceptance.evidence.encoding import canonical_go_json
from scripts.acceptance.evidence.records import _read_control_record
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.lifetime.closure import validate_managed_lifetime_closure
from scripts.acceptance.workspaces import checkpoint_records as records
from scripts.acceptance.workspaces.closure import validate_managed_workspace_operation_closure
from scripts.acceptance.workspaces.tests.checkpoint import BOOT
from scripts.acceptance.workspaces.tests.checkpoint import DEADLINE
from scripts.acceptance.workspaces.tests.checkpoint import OTHER_BOOT
from scripts.acceptance.workspaces.tests.checkpoint import attempt
from scripts.acceptance.workspaces.tests.checkpoint import candidate
from scripts.acceptance.workspaces.tests.checkpoint import checkpointed_receipt
from scripts.acceptance.workspaces.tests.checkpoint import go_request
from scripts.acceptance.workspaces.tests.checkpoint import ordinary_request
from scripts.acceptance.workspaces.tests.checkpoint import ordinary_target
from scripts.acceptance.workspaces.tests.checkpoint import removal_request
from scripts.acceptance.workspaces.tests.checkpoint import request_bytes


class ReceiptJournalOptions(TypedDict):
    cause: NotRequired[str]
    wait: NotRequired[str]
    termination: NotRequired[str | None]
    legacy: NotRequired[bool]
    success: NotRequired[bool]


ROOT = "1" * 32
CHECKPOINT = "2" * 32
REMOVAL = "a" * 32
OTHER_REMOVAL = "b" * 32


def write_record(path: Path, value: object) -> None:
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    path.write_bytes(canonical_go_json(value))
    path.chmod(0o600)


def lifetime_records(operation: str, request_digest: str) -> dict[str, dict[str, object]]:
    """Return one closed workspace-operation lifetime, as the shared validator expects."""
    owner = {"schema_version": 1, "root_id": ROOT, "task_id": operation, "owner_kind": "workspace",
             "owner_sha256": request_digest, "scope_kind": "process-group",
             "assurance": "cooperative", "boot_id": BOOT, "deadline": DEADLINE}
    intent = {**owner, "scope_plan": "fixture-plan", "created_at": "2026-09-15T00:00:01Z"}
    registration = {**owner, "scope_id": "fixture-scope", "created_at": "2026-09-15T00:00:02Z"}
    registration_digest = sha(canonical_go_json(registration))
    worker = {"schema_version": 1, "root_id": ROOT, "task_id": operation,
              "registration_sha256": registration_digest, "pid": 2001,
              "process_start": "fixture-worker", "boot_id": BOOT,
              "started_at": "2026-09-15T00:00:03Z"}
    launch = {"schema_version": 1, "root_id": ROOT, "task_id": operation,
              "registration_sha256": registration_digest, "sequence": 1, "pid": 2002,
              "process_start": "fixture-launch", "pgid": 2002, "started_at": "2026-09-15T00:00:04Z"}
    termination = {"schema_version": 1, "root_id": ROOT, "task_id": operation,
                   "registration_sha256": registration_digest, "launch_count": 1,
                   "launch_set_sha256": sha(canonical_go_json([launch])), "cause": "completed",
                   "scope_empty": True, "observed_at": "2026-09-15T00:00:06Z"}
    wait = {"schema_version": 1, "root_id": ROOT, "task_id": operation,
            "registration_sha256": registration_digest,
            "worker_sha256": sha(canonical_go_json(worker)), "child_pid": 2001,
            "result": "success", "exit_code": 0, "observed_at": "2026-09-15T00:00:05Z"}
    return {
        "lifetime-intent.json": intent, "lifetime-registration.json": registration,
        "lifetime-worker.json": worker, "lifetime-launch-00000000000000000001.json": launch,
        "lifetime-termination.json": termination, "lifetime-worker-wait.json": wait,
        "start.json": {"schema_version": 1, "request_sha256": request_digest},
    }


def recovered_wait(wait: dict[str, object], *, proof: str = "exact-worker",
                   observed_boot: str = BOOT) -> dict[str, object]:
    """Replace a native Wait with a registered worker absence."""
    recovered = {key: value for key, value in wait.items() if key != "exit_code"}
    recovered.update(result="absent", observed_at="2026-09-14T00:00:00Z",
                     absence_proof=proof, observed_boot_id=observed_boot)
    return recovered


def unregistered_lifetime(lifetime: dict[str, dict[str, object]]) -> dict[str, dict[str, object]]:
    """Reduce a lifetime to its intent and an unregistered-disposed absence."""
    intent = lifetime["lifetime-intent.json"]
    return {"lifetime-intent.json": intent, "lifetime-worker-wait.json": {
        "schema_version": 1, "root_id": ROOT, "task_id": intent["task_id"],
        "registration_sha256": "", "child_pid": 0, "result": "absent",
        "observed_at": "2026-09-14T00:00:00Z", "absence_proof": "unregistered-disposed",
        "observed_boot_id": BOOT, "intent_sha256": sha(canonical_go_json(intent))}}


class CheckpointClosureScanTests(unittest.TestCase):
    def setUp(self) -> None:
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.state = Path(temporary.name) / "state"
        self.state.mkdir(mode=0o700)
        self.operations = self.state / "workspace-operations"
        write_record(self.state / "root.json", {
            "schema_version": 1, "root_id": ROOT, "created_at": "2026-09-15T00:00:00Z"})

    def journal(self, request: dict[str, object]) -> tuple[Path, str]:
        request = {**request, "deadline": DEADLINE}
        directory = self.operations / str(request["operation_id"])
        directory.mkdir(mode=0o700, parents=True)
        data = request_bytes(request)
        (directory / "request.json").write_bytes(data)
        (directory / "request.json").chmod(0o600)
        return directory, sha(data)

    def close(self, directory: Path, request_digest: str, *, wait: str = "native",
              cause: str = "completed") -> tuple[str, str]:
        """Write a closed lifetime and return its termination and Wait record digests.

        wait is native, failed (the bound native Wait exited with an error),
        recovered (exact worker), previous-boot (absence on another boot),
        missing, or unregistered (intent-only absence).
        """
        lifetime = lifetime_records(directory.name, request_digest)
        object_at(lifetime, "lifetime-termination.json")["cause"] = cause
        if wait == "failed":
            object_at(lifetime, "lifetime-worker-wait.json").update(result="exit-error", exit_code=1)
        if wait == "recovered":
            lifetime["lifetime-worker-wait.json"] = recovered_wait(lifetime["lifetime-worker-wait.json"])
        if wait == "previous-boot":
            lifetime["lifetime-worker-wait.json"] = recovered_wait(
                lifetime["lifetime-worker-wait.json"], proof="previous-boot", observed_boot=OTHER_BOOT)
        if wait == "unregistered":
            lifetime = unregistered_lifetime(lifetime)
        for name, value in lifetime.items():
            if wait != "missing" or name != "lifetime-worker-wait.json":
                write_record(directory / name, value)
        termination = lifetime.get("lifetime-termination.json")
        return ("" if termination is None else sha(canonical_go_json(termination)),
                sha(canonical_go_json(lifetime["lifetime-worker-wait.json"])))

    def publish_previous_boot_absence(self, directory: Path, *, observed_boot: str = OTHER_BOOT) -> None:
        """Publish the later worker absence over a closed lifetime that has no Wait."""
        lifetime = lifetime_records(directory.name, sha((directory / "request.json").read_bytes()))
        write_record(directory / "lifetime-worker-wait.json", recovered_wait(
            lifetime["lifetime-worker-wait.json"], proof="previous-boot", observed_boot=observed_boot))

    def receipt_journal(self, path: str, *, cause: str = "previous-boot", wait: str = "missing",
                        legacy: bool = True, success: bool = False,
                        termination: str | None = None) -> tuple[Path, Path]:
        """Write a creation or sole removal journal with one canonical stored receipt.

        Return the journal whose lifetime the receipt closes and the receipt path.
        A legacy receipt names only the termination, as the coordinator records a
        registered previous-boot termination without a worker Wait.
        """
        if path == "creation":
            directory, digest = self.journal(ordinary_request(ROOT, CHECKPOINT))
        else:
            _, creation_digest, _ = self.checkpoint()
            directory, digest = self.journal(removal_request(CHECKPOINT, creation_digest, root=ROOT))
        actual_termination, wait_digest = self.close(directory, digest, wait=wait, cause=cause)
        closure: dict[str, object] = {"termination_sha256": termination or actual_termination}
        if legacy:
            closure["lifetime_closure"] = "legacy-previous-boot"
        else:
            closure["worker_wait_sha256"] = wait_digest
        if path == "creation":
            request = {**ordinary_request(ROOT, CHECKPOINT), "deadline": DEADLINE}
            value = candidate(request, digest, ordinary_target())
            write_record(directory / records.CHECKPOINT_CANDIDATE_RECORD, value)
            receipt = {"schema_version": 1, "operation_id": CHECKPOINT, "request_sha256": digest,
                       **closure, **({"status": "checkpointed", "candidate": value} if success else {
                           "status": "unavailable", "reason_code": "checkpoint_result_unavailable"})}
            receipt_path = directory / records.CHECKPOINT_RECEIPT_RECORD
            data = records.canonical_checkpoint_receipt_bytes(receipt, request, digest, "fixture receipt")
        else:
            reference = attempt(CHECKPOINT, 1, REMOVAL, digest)
            creation = self.operations / CHECKPOINT
            write_record(creation / records.checkpoint_removal_name("attempt", 1), reference)
            receipt = {"schema_version": 1, "attempt": reference, **closure,
                       **({"status": "removed"} if success else {
                           "status": "unavailable", "reason_code": "checkpoint_removal_failed"})}
            receipt_path = creation / records.checkpoint_removal_name("receipt", 1)
            data = records.canonical_checkpoint_removal_receipt_bytes(
                receipt, reference, "fixture removal receipt")
        # The canonical encoders restore Go field order for the merged fields.
        receipt_path.write_bytes(data)
        receipt_path.chmod(0o600)
        return directory, receipt_path

    def receipt_status(self, path: str) -> object:
        checkpoint = object_at(self.scan(), "workspace", CHECKPOINT, "checkpoint")
        return checkpoint["status"] if path == "creation" else object_at(checkpoint, "removals", 0)["status"]

    def checkpoint(self, *, wait: str = "native", receipt: bool = True) -> tuple[Path, str, dict[str, object]]:
        directory, digest = self.journal(ordinary_request(ROOT, CHECKPOINT))
        termination, wait_digest = self.close(directory, digest, wait=wait)
        value = candidate({**ordinary_request(ROOT, CHECKPOINT)}, digest, ordinary_target())
        write_record(directory / records.CHECKPOINT_CANDIDATE_RECORD, value)
        if receipt:
            write_record(directory / records.CHECKPOINT_RECEIPT_RECORD,
                         checkpointed_receipt(value, termination, wait_digest))
        return directory, digest, value

    def removal(self, checkpoint_digest: str, *, operation: str = REMOVAL, sequence: int | None = 1,
                status: str | None = "removed", wait: str = "native") -> tuple[Path, str]:
        """Write one removal journal and, unless unregistered, its attempt and receipt.

        wait="unsubmitted" leaves the removal journal with only its request.
        """
        directory, digest = self.journal(removal_request(
            CHECKPOINT, checkpoint_digest, root=ROOT, operation=operation))
        termination = wait_digest = ""
        if wait != "unsubmitted":
            termination, wait_digest = self.close(directory, digest, wait=wait)
        if sequence is None:
            return directory, digest
        reference = attempt(CHECKPOINT, sequence, operation, digest)
        creation = self.operations / CHECKPOINT
        write_record(creation / records.checkpoint_removal_name("attempt", sequence), reference)
        if status is not None:
            receipt = {"schema_version": 1, "attempt": reference, "status": status,
                       "termination_sha256": termination, "worker_wait_sha256": wait_digest}
            if status == "unavailable":
                receipt["reason_code"] = "checkpoint_removal_failed"
            # The canonical encoder restores Go field order after the late reason_code.
            path = creation / records.checkpoint_removal_name("receipt", sequence)
            path.write_bytes(records.canonical_checkpoint_removal_receipt_bytes(
                receipt, reference, "fixture removal receipt"))
            path.chmod(0o600)
        return directory, digest

    def scan(self) -> dict[str, object]:
        return validate_managed_lifetime_closure(self.state)

    def test_checkpoint_only_root_is_scanned_with_native_success(self) -> None:
        _, digest, _ = self.checkpoint()
        self.removal(digest)
        closure = self.scan()
        self.assertEqual(closure["tasks"], {})
        creation = object_at(closure, "workspace", CHECKPOINT)
        self.assertEqual(creation["mode"], "terminated")
        self.assertEqual(creation["checkpoint"], {
            "candidate": True, "status": "checkpointed",
            "removals": [{"sequence": 1, "operation_id": REMOVAL, "status": "removed"}]})
        self.assertEqual(object_at(closure, "workspace", REMOVAL)["checkpoint_removal"],
                         {"checkpoint_id": CHECKPOINT, "sequence": 1})

    def test_success_over_failed_native_wait_is_refused(self) -> None:
        # A registered native closure whose bound Wait failed cannot back a
        # successful receipt, for creation or removal (#254).
        with self.subTest("creation"):
            self.checkpoint(wait="failed")
            with self.assertRaisesRegex(AcceptanceFailure, "success has no native worker Wait that admits success"):
                self.scan()
        with self.subTest("removal"):
            self.reset()
            _, digest, _ = self.checkpoint()
            self.removal(digest, wait="failed")
            with self.assertRaisesRegex(AcceptanceFailure, "success has no native worker Wait that admits success"):
                self.scan()

    def test_pending_or_missing_wait_never_qualifies(self) -> None:
        directory, _, _ = self.checkpoint(wait="missing")
        with self.assertRaises(AcceptanceFailure):
            self.scan()
        (directory / "lifetime-worker-wait.json").unlink(missing_ok=True)
        lock = directory / ".lifetime-owner.lock"
        lock.write_bytes(b"")
        lifetime = lifetime_records(CHECKPOINT, sha((directory / "request.json").read_bytes()))
        write_record(directory / "lifetime-worker-wait.json", lifetime["lifetime-worker-wait.json"])
        with lock.open("r+b") as held:
            fcntl.flock(held.fileno(), fcntl.LOCK_EX)
            with self.assertRaises(AcceptanceFailure):
                self.scan()
            fcntl.flock(held.fileno(), fcntl.LOCK_UN)
        self.assertEqual(object_at(self.scan(), "workspace", CHECKPOINT, "checkpoint")["status"], "checkpointed")

    def test_recovered_absence_cannot_be_advertised_as_success(self) -> None:
        directory, _, _ = self.checkpoint(wait="recovered")
        receipt = directory / records.CHECKPOINT_RECEIPT_RECORD
        stored = canonical_go_json(self.read(receipt))
        self.assertIn(b'"worker_wait_sha256"', stored)
        with self.assertRaises(AcceptanceFailure) as refused:
            self.scan()
        self.assertIn("native worker Wait", str(refused.exception))
        value = self.read(receipt)
        write_record(receipt, {
            "schema_version": 1, "operation_id": CHECKPOINT,
            "request_sha256": value["request_sha256"], "status": "unavailable",
            "reason_code": "checkpoint_result_unavailable",
            "termination_sha256": value["termination_sha256"],
            "worker_wait_sha256": value["worker_wait_sha256"]})
        self.assertEqual(object_at(self.scan(), "workspace", CHECKPOINT, "checkpoint")["status"], "unavailable")

    def test_receipt_closure_must_equal_actual_lifetime_records(self) -> None:
        directory, _, _ = self.checkpoint()
        receipt = directory / records.CHECKPOINT_RECEIPT_RECORD
        for field in ("termination_sha256", "worker_wait_sha256"):
            value = self.read(receipt)
            original = value[field]
            value[field] = "9" * 64
            write_record(receipt, value)
            with self.subTest(field), self.assertRaises(AcceptanceFailure):
                self.scan()
            value[field] = original
            write_record(receipt, value)
        self.scan()

    def test_unlaunched_receipt_binds_the_fence(self) -> None:
        directory, digest = self.journal(ordinary_request(ROOT, CHECKPOINT))
        fence = {"schema_version": 1, "root_id": ROOT, "task_id": CHECKPOINT,
                 "owner_kind": "workspace", "owner_sha256": digest, "deadline": DEADLINE,
                 "cause": "deadline-expired", "observed_at": "2026-09-15T00:01:01Z"}
        write_record(directory / "lifetime-unlaunched.json", fence)
        receipt = {"schema_version": 1, "operation_id": CHECKPOINT, "request_sha256": digest,
                   "status": "unavailable", "reason_code": "checkpoint_not_launched",
                   "unlaunched_sha256": sha(canonical_go_json(fence))}
        write_record(directory / records.CHECKPOINT_RECEIPT_RECORD, receipt)
        self.assertEqual(object_at(self.scan(), "workspace", CHECKPOINT, "checkpoint")["status"], "unavailable")
        receipt["unlaunched_sha256"] = "9" * 64
        write_record(directory / records.CHECKPOINT_RECEIPT_RECORD, receipt)
        with self.assertRaises(AcceptanceFailure):
            self.scan()

    def test_receipt_without_closure_and_corrupt_candidate_fail_closed(self) -> None:
        directory, digest = self.journal(ordinary_request(ROOT, CHECKPOINT))
        write_record(directory / records.CHECKPOINT_RECEIPT_RECORD, {
            "lifetime_closure": "unregistered-recovered", "schema_version": 1,
            "operation_id": CHECKPOINT, "request_sha256": digest, "status": "unavailable",
            "reason_code": "checkpoint_not_launched", "worker_wait_sha256": "0" * 64})
        with self.assertRaises(AcceptanceFailure):
            self.scan()
        (directory / records.CHECKPOINT_RECEIPT_RECORD).unlink()
        self.assertEqual(object_at(self.scan(), "workspace", CHECKPOINT)["mode"], "unsubmitted")
        for name, mutate in {
                "candidate bytes": lambda path: path.write_bytes(b"{ " + path.read_bytes()[1:]),
                "candidate missing": lambda path: path.unlink(),
                "candidate differs": lambda path: write_record(path, {
                    **self.read(path), "index_sha256": "9" * 64}),
        }.items():
            with self.subTest(name):
                self.reset()
                creation, _, _ = self.checkpoint()
                mutate(creation / records.CHECKPOINT_CANDIDATE_RECORD)
                with self.assertRaises(AcceptanceFailure):
                    self.scan()

    def test_removal_history_must_be_contiguous_and_bound(self) -> None:
        cases = {
            "noncontiguous": lambda digest: self.removal(digest, sequence=2, status=None),
            "orphan receipt": lambda digest: self.orphan_receipt(digest),
            "duplicate operation": lambda digest: self.duplicate_attempt(digest),
            "malformed name": lambda digest: write_record(
                self.operations / CHECKPOINT / "removal-attempt-1.json", {}),
            "removed without candidate": lambda digest: (
                self.removal(digest),
                (self.operations / CHECKPOINT / records.CHECKPOINT_CANDIDATE_RECORD).unlink(),
                (self.operations / CHECKPOINT / records.CHECKPOINT_RECEIPT_RECORD).unlink()),
            "recovered removal success": lambda digest: self.removal(digest, wait="recovered"),
            "foreign removal request": lambda digest: self.removal("9" * 64),
            "submitted unregistered removal": lambda digest: self.removal(
                digest, operation=OTHER_REMOVAL, sequence=None),
        }
        for name, build in cases.items():
            with self.subTest(name):
                self.reset()
                _, digest, _ = self.checkpoint()
                build(digest)
                with self.assertRaises(AcceptanceFailure):
                    self.scan()

    def test_pending_attempt_and_unsubmitted_loser_remain_cleanable(self) -> None:
        _, digest, _ = self.checkpoint()
        self.removal(digest, status=None)
        self.journal(removal_request(CHECKPOINT, digest, root=ROOT, operation=OTHER_REMOVAL))
        closure = self.scan()["workspace"]
        self.assertEqual(object_at(closure, CHECKPOINT, "checkpoint")["removals"],
                         [{"sequence": 1, "operation_id": REMOVAL, "status": None}])
        self.assertEqual(object_at(closure, OTHER_REMOVAL)["mode"], "unsubmitted")
        self.assertEqual(object_at(closure, OTHER_REMOVAL)["checkpoint_removal"],
                         {"checkpoint_id": CHECKPOINT, "sequence": None})

    def test_prior_removal_attempts_require_unavailable_receipts(self) -> None:
        for prior in (None, "removed", "nothing_to_remove"):
            with self.subTest(prior=prior):
                self.reset()
                _, digest, _ = self.checkpoint()
                self.removal(digest, status=prior)
                self.removal(digest, operation=OTHER_REMOVAL, sequence=2, status="nothing_to_remove")
                with self.assertRaisesRegex(
                        AcceptanceFailure, "prior attempt without an unavailable receipt"):
                    self.scan()

    def test_unavailable_prefix_keeps_head_outcomes(self) -> None:
        for head, wait in (("removed", "native"), (None, "native"), (None, "unsubmitted")):
            with self.subTest(head=head, wait=wait):
                self.reset()
                _, digest, _ = self.checkpoint()
                self.removal(digest, status="unavailable")
                self.removal(digest, operation=OTHER_REMOVAL, sequence=2, status=head, wait=wait)
                closure = self.scan()["workspace"]
                self.assertEqual(object_at(closure, CHECKPOINT, "checkpoint")["removals"], [
                    {"sequence": 1, "operation_id": REMOVAL, "status": "unavailable"},
                    {"sequence": 2, "operation_id": OTHER_REMOVAL, "status": head}])
                self.assertEqual(object_at(closure, OTHER_REMOVAL)["mode"],
                                 "terminated" if wait == "native" else "unsubmitted")
        with self.subTest("sole unsubmitted head"):
            self.reset()
            _, digest, _ = self.checkpoint()
            self.removal(digest, status=None, wait="unsubmitted")
            self.assertEqual(object_at(self.scan(), "workspace", CHECKPOINT, "checkpoint")["removals"],
                             [{"sequence": 1, "operation_id": REMOVAL, "status": None}])

    def test_receiptless_head_needs_independent_lifetime_closure(self) -> None:
        with self.subTest("missing Wait"):
            _, digest, _ = self.checkpoint()
            self.removal(digest, status="unavailable")
            self.removal(digest, operation=OTHER_REMOVAL, sequence=2, status=None, wait="missing")
            with self.assertRaisesRegex(AcceptanceFailure, "worker Wait is missing"):
                self.scan()
        with self.subTest("live owner"):
            self.reset()
            _, digest, _ = self.checkpoint()
            self.removal(digest, status="unavailable")
            head, _ = self.removal(digest, operation=OTHER_REMOVAL, sequence=2, status=None)
            lock = head / ".lifetime-owner.lock"
            lock.write_bytes(b"")
            with lock.open("r+b") as held:
                fcntl.flock(held.fileno(), fcntl.LOCK_EX)
                with self.assertRaisesRegex(AcceptanceFailure, "lifetime owner is still active"):
                    self.scan()
                fcntl.flock(held.fileno(), fcntl.LOCK_UN)

    def test_legacy_receipt_survives_previous_boot_absence(self) -> None:
        for path in ("creation", "removal"):
            with self.subTest(path):
                self.reset()
                lifetime, receipt = self.receipt_journal(path)
                before = receipt.read_bytes()
                self.assertEqual(self.receipt_status(path), "unavailable")
                self.publish_previous_boot_absence(lifetime)
                self.assertEqual(self.receipt_status(path), "unavailable")
                self.assertEqual(receipt.read_bytes(), before)
                self.assertEqual(object_at(self.scan(), "workspace", lifetime.name)["mode"], "recovered")

    def test_recovered_receipt_after_previous_boot_absence_stays_valid(self) -> None:
        for path in ("creation", "removal"):
            with self.subTest(path):
                self.reset()
                self.receipt_journal(path, wait="previous-boot", legacy=False)
                self.assertEqual(self.receipt_status(path), "unavailable")

    def test_legacy_receipt_refusals_after_absence(self) -> None:
        cases: dict[str, tuple[ReceiptJournalOptions, dict[str, str] | None, str]] = {
            "wrong termination digest": (
                {"termination": "9" * 64}, {}, "closure does not match"),
            "wrong termination cause": ({"cause": "completed"}, {}, "closure does not match"),
            "malformed absence": ({}, {"observed_boot": BOOT}, "absence witness mismatch"),
            "recovered success": (
                {"wait": "previous-boot", "legacy": False, "success": True}, None,
                "success has no native worker Wait"),
            "unregistered lifetime": (
                {"wait": "unregistered", "termination": "9" * 64}, None, "closure does not match"),
        }
        for path in ("creation", "removal"):
            for name, (journal, publish, reason) in cases.items():
                with self.subTest(path=path, case=name):
                    self.reset()
                    lifetime, _ = self.receipt_journal(path, **journal)
                    if publish is not None:
                        self.publish_previous_boot_absence(lifetime, **publish)
                    with self.assertRaisesRegex(AcceptanceFailure, reason):
                        self.scan()
            with self.subTest(path=path, case="native Wait after legacy"):
                self.reset()
                lifetime, _ = self.receipt_journal(path)
                native = lifetime_records(lifetime.name, sha((lifetime / "request.json").read_bytes()))
                write_record(lifetime / "lifetime-worker-wait.json", native["lifetime-worker-wait.json"])
                with self.assertRaisesRegex(AcceptanceFailure, "closure does not match"):
                    self.scan()
            with self.subTest(path=path, case="legacy success"):
                self.reset()
                with self.assertRaisesRegex(AcceptanceFailure, "success lacks native closure encoding"):
                    self.receipt_journal(path, success=True)

    def test_legacy_receipt_with_live_owner_is_refused(self) -> None:
        for path in ("creation", "removal"):
            with self.subTest(path):
                self.reset()
                lifetime, _ = self.receipt_journal(path)
                self.publish_previous_boot_absence(lifetime)
                lock = lifetime / ".lifetime-owner.lock"
                lock.write_bytes(b"")
                with lock.open("r+b") as held:
                    fcntl.flock(held.fileno(), fcntl.LOCK_EX)
                    with self.assertRaisesRegex(AcceptanceFailure, "lifetime owner is still active"):
                        self.scan()
                    fcntl.flock(held.fileno(), fcntl.LOCK_UN)

    def test_checkpoint_records_are_refused_in_other_kinds(self) -> None:
        for kind in ("capture", "checkpoint-remove"):
            with self.subTest(kind):
                self.reset()
                request = go_request(kind) if kind == "capture" else removal_request(
                    CHECKPOINT, "f" * 64, root=ROOT)
                request.update(root_id=ROOT)
                directory, _ = self.journal(request)
                write_record(directory / records.CHECKPOINT_CANDIDATE_RECORD, {})
                with self.assertRaises(AcceptanceFailure):
                    validate_managed_workspace_operation_closure(directory, ROOT)

    def orphan_receipt(self, digest: str) -> None:
        _, removal_digest = self.removal(digest, status=None)
        reference = attempt(CHECKPOINT, 2, REMOVAL, removal_digest)
        write_record(self.operations / CHECKPOINT / records.checkpoint_removal_name("receipt", 2), {
            "schema_version": 1, "attempt": reference, "status": "unavailable",
            "reason_code": "checkpoint_removal_failed", "termination_sha256": "f" * 64,
            "worker_wait_sha256": "0" * 64})

    def duplicate_attempt(self, digest: str) -> None:
        _, removal_digest = self.removal(digest, status=None)
        write_record(self.operations / CHECKPOINT / records.checkpoint_removal_name("attempt", 2),
                     attempt(CHECKPOINT, 2, REMOVAL, removal_digest))

    def reset(self) -> None:
        """Remove every journal this test wrote, keeping the owned state root."""
        if self.operations.exists():
            shutil.rmtree(self.operations)

    @staticmethod
    def read(path: Path) -> dict[str, object]:
        return _read_control_record(path, "fixture record")


if __name__ == "__main__":
    unittest.main()
