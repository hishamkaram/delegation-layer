"""Pure managed-lifetime and no-launch fence validation over supplied facts."""

from __future__ import annotations

from collections.abc import Mapping
from datetime import datetime
import posixpath
from typing import TypeGuard
from scripts.acceptance.evidence.digests import sha
from scripts.acceptance.evidence.encoding import canonical_go_json
from scripts.acceptance.evidence.limits import MAX_CONTROL_BYTES
from scripts.acceptance.evidence.timestamps import _canonical_timestamp
from scripts.acceptance.evidence.timestamps import _timestamp_at_or_after
from scripts.acceptance.evidence.timestamps import _timestamp_before
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.evidence.validation import _exact_keys
from scripts.acceptance.evidence.validation import _hex_digest
from scripts.acceptance.evidence.validation import require
from scripts.acceptance.lifetime.identity import _lifetime_token


# Go decodes a record's `int` fields as int64 on the supported 64-bit hosts.
GO_INT_MIN = -(1 << 63)
GO_INT_MAX = (1 << 63) - 1


def _go_int(value: object) -> TypeGuard[int]:
    """Report whether a decoded JSON value is one Go `int` would accept (never bool)."""
    return type(value) is int and GO_INT_MIN <= value <= GO_INT_MAX


def _lifetime_deadline(record: Mapping[str, object], owner_kind: str,
                       label: str) -> tuple[datetime, int] | None:
    unlimited = record.get("unlimited", False)
    require(type(unlimited) is bool, label + " unlimited marker must be boolean")
    # Go omits the zero marker; a written-out false is evidence Go never wrote.
    require(unlimited or "unlimited" not in record, label + " unlimited marker is not canonical")
    if unlimited:
        require(owner_kind == "task" and record.get("deadline") == "",
                label + " unlimited execution requires a task owner and no deadline")
        return None
    return _canonical_timestamp(record.get("deadline"), label + " deadline")


def _validate_lifetime_intent(
        *, created_floor: tuple[datetime, int] | None,
        evidence: str,
        expected_deadline: str | None,
        intent: dict[str, object],
        owner_digest: str,
        owner_kind: str,
        recovered: bool,
        root: str,
        task: str,
        window_deadline: tuple[datetime, int] | None,
) -> tuple[str, str, tuple[datetime, int]]:
    _exact_keys(intent, {
        "schema_version", "root_id", "task_id", "owner_kind", "owner_sha256",
        "scope_kind", "assurance", "scope_plan", "boot_id", "deadline", "created_at",
    }, {"unlimited"}, label=f"{evidence} lifetime intent for {task}")
    require(type(intent.get("schema_version")) is int and intent["schema_version"] == 1 and
            intent.get("root_id") == root and intent.get("task_id") == task and
            intent.get("owner_kind") == owner_kind and
            intent.get("owner_sha256") == owner_digest,
            f"{evidence} lifetime intent binding mismatch for {task}")
    scope_kind = intent.get("scope_kind")
    assurance = intent.get("assurance")
    if (not isinstance(scope_kind, str) or not isinstance(assurance, str) or
            not ((scope_kind == "cgroup-v2" and assurance == "exact") or
                 (scope_kind == "process-group" and assurance == "cooperative"))):
        raise AcceptanceFailure(f"{evidence} lifetime intent scope is invalid for {task}")
    intent_deadline = _lifetime_deadline(
        intent, owner_kind, f"{evidence} lifetime intent for {task}")
    require(_lifetime_token(intent.get("scope_plan")) and
            _lifetime_token(intent.get("boot_id")) and
            (expected_deadline is None or intent.get("deadline") == expected_deadline) and
            (window_deadline is None or intent_deadline == window_deadline),
            f"{evidence} lifetime intent facts are invalid for {task}")
    intent_created = _canonical_timestamp(
        intent.get("created_at"), f"{evidence} lifetime intent created_at for {task}")
    require(recovered or ((created_floor is None or _timestamp_at_or_after(intent_created, created_floor)) and
            (window_deadline is None or _timestamp_before(intent_created, window_deadline))),
            f"{evidence} lifetime intent time is invalid for {task}")
    return scope_kind, assurance, intent_created


CUSTODY_PLACEMENT_FIELDS = frozenset({"version", "pool_root", "pool_id"})
CUSTODY_PLACEMENT_VERSION = 1


def validate_custody_placement(placement: object, label: str) -> dict[str, object]:
    """Check an optional registration's custody placement against Go's lexical contract.

    Mirrors task.ValidateLifetimeCustodyPlacement: exactly the three keys, integer
    version 1, a nonblank NUL-free absolute path that is already clean (Go's
    IsCanonicalCwd), and a 64-lowercase-hex pool id. It never consults the
    filesystem, so a pool that no longer exists is still a valid observation.
    """
    if not isinstance(placement, dict):
        raise AcceptanceFailure(f"{label} is not an object")
    _exact_keys(placement, CUSTODY_PLACEMENT_FIELDS, label=label)
    require(type(placement["version"]) is int and placement["version"] == CUSTODY_PLACEMENT_VERSION,
            f"{label} version is unsupported")
    pool_root = placement["pool_root"]
    if not isinstance(pool_root, str):
        raise AcceptanceFailure(f"{label} pool root is not text")
    require(_clean_absolute_path(pool_root), f"{label} pool root is not a clean absolute path")
    require(_hex_digest(placement["pool_id"]), f"{label} pool id is not 64 lowercase hex")
    return placement


def _clean_absolute_path(value: str) -> bool:
    # Go's filepath.Clean keeps one leading slash where POSIX normpath keeps two.
    return ("\x00" not in value and value.startswith("/") and not value.startswith("//") and
            posixpath.normpath(value) == value)


def _validate_lifetime_registration(
        *, assurance: str,
        evidence: str,
        intent: dict[str, object],
        intent_created: tuple[datetime, int],
        owner_digest: str,
        owner_kind: str,
        recovered: bool,
        registration: dict[str, object],
        root: str,
        scope_kind: str,
        task: str,
        window_deadline: tuple[datetime, int] | None,
) -> tuple[datetime, int]:
    _exact_keys(registration, {
        "schema_version", "root_id", "task_id", "owner_kind", "owner_sha256",
        "scope_kind", "assurance", "scope_id", "boot_id", "deadline", "created_at",
    }, {"custody_placement", "unlimited"}, label=f"{evidence} lifetime registration for {task}")
    _lifetime_deadline(registration, owner_kind, f"{evidence} lifetime registration for {task}")
    if "custody_placement" in registration:
        # The generic Go control-store record carries a placement for any owner kind.
        validate_custody_placement(
            registration["custody_placement"], f"{evidence} lifetime registration custody placement for {task}")
    require(type(registration.get("schema_version")) is int and
            registration["schema_version"] == 1 and
            registration.get("root_id") == root and registration.get("task_id") == task and
            registration.get("owner_kind") == owner_kind and
            registration.get("owner_sha256") == owner_digest and
            registration.get("scope_kind") == scope_kind and
            registration.get("assurance") == assurance and
            registration.get("boot_id") == intent.get("boot_id") and
            registration.get("deadline") == intent.get("deadline") and
            registration.get("unlimited", False) == intent.get("unlimited", False) and
            _lifetime_token(registration.get("scope_id")),
            f"{evidence} lifetime registration binding mismatch for {task}")
    registration_created = _canonical_timestamp(
        registration.get("created_at"), f"{evidence} lifetime registration created_at for {task}")
    require(recovered or (_timestamp_at_or_after(registration_created, intent_created) and
            (window_deadline is None or _timestamp_before(registration_created, window_deadline))),
            f"{evidence} lifetime registration time is invalid for {task}")
    return registration_created


def _validate_lifetime_wait(
        *, assurance: str,
        evidence: str,
        launches: list[dict[str, object]],
        recovered: bool,
        registration_digest: str,
        root: str,
        task: str,
        wait: dict[str, object] | None,
        worker: dict[str, object] | None,
        worker_digest: str,
        worker_started: tuple[datetime, int],
) -> None:
    if wait is not None and not recovered:
        _exact_keys(wait, {
            "schema_version", "root_id", "task_id", "registration_sha256",
            "child_pid", "result", "observed_at",
        }, {"worker_sha256", "exit_code", "intent_sha256", "absence_proof", "observed_boot_id"},
            label=f"{evidence} lifetime worker Wait for {task}")
        # Absence fields belong only to a recovered absence disposition.
        require(all(key not in wait for key in ("intent_sha256", "absence_proof", "observed_boot_id")),
                f"{evidence} lifetime worker Wait binding mismatch for {task}")
        wait_result = wait.get("result")
        # Go's DecodeStrict rejects an explicit null for every present field;
        # only omission yields a nil exit code.
        exit_code = wait.get("exit_code")
        exit_code_omitted = "exit_code" not in wait
        require(exit_code_omitted or _go_int(exit_code),
                f"{evidence} lifetime worker Wait exit code is invalid for {task}")
        worker_sha = wait.get("worker_sha256", "")
        child_pid = wait.get("child_pid")
        started_wait = (
            (wait_result == "success" and exit_code == 0 and not exit_code_omitted) or
            (wait_result == "exit-error" and not exit_code_omitted and exit_code != 0) or
            wait_result == "wait-error")
        # A workerless disposition carries no worker digest; Go omits it.
        workerless = "worker_sha256" not in wait
        not_started = (wait_result == "not-started" and workerless and
                       child_pid == 0 and exit_code_omitted)
        if not (type(wait.get("schema_version")) is int and wait["schema_version"] == 1 and
                wait.get("root_id") == root and wait.get("task_id") == task and
                wait.get("registration_sha256") == registration_digest and
                (worker_sha == "" or _hex_digest(worker_sha)) and
                _go_int(child_pid) and (started_wait or not_started)):
            raise AcceptanceFailure(f"{evidence} lifetime worker Wait binding mismatch for {task}")
        if worker is None:
            # A not-started disposition launched nothing. A started child Wait
            # without a bound worker identity: the worker never received its
            # hello acknowledgement, so it launched nothing. Only an exact
            # scope proves that independently of the launch set.
            unbound_started = (started_wait and workerless and child_pid > 0 and
                               (assurance == "exact" or not launches))
            require((not_started and not launches) or unbound_started,
                    f"{evidence} lifetime worker Wait binding mismatch for {task}")
        else:
            require(worker_sha == worker_digest and child_pid == worker["pid"] and started_wait,
                    f"{evidence} lifetime worker Wait binding mismatch for {task}")
        wait_observed = _canonical_timestamp(
            wait.get("observed_at"), f"{evidence} lifetime worker Wait observed_at for {task}")
        require(_timestamp_at_or_after(wait_observed, worker_started),
                f"{evidence} lifetime worker Wait time is invalid for {task}")


def _validate_lifetime_termination(
        *, evidence: str,
        launches: list[dict[str, object]],
        recovered: bool,
        registration_created: tuple[datetime, int],
        registration_digest: str,
        root: str,
        task: str,
        termination: dict[str, object],
        wait: dict[str, object] | None,
) -> None:
    _exact_keys(termination, {
        "schema_version", "root_id", "task_id", "registration_sha256", "launch_count",
        "launch_set_sha256", "cause", "scope_empty", "observed_at",
    }, label=f"{evidence} lifetime termination for {task}")
    launch_set_digest = sha(canonical_go_json(
        [_canonical_lifetime_launch(launch, label=f"{evidence} lifetime launch for {task}")
         for launch in launches]))
    cause = termination.get("cause")
    require(type(termination.get("schema_version")) is int and
            termination["schema_version"] == 1 and
            termination.get("root_id") == root and termination.get("task_id") == task and
            termination.get("registration_sha256") == registration_digest and
            type(termination.get("launch_count")) is int and
            termination["launch_count"] == len(launches) and
            termination.get("launch_set_sha256") == launch_set_digest and
            isinstance(cause, str) and cause in {
                "completed", "budget", "output-silence", "requested", "recovery", "previous-boot"} and
            termination.get("scope_empty") is True,
            f"{evidence} lifetime termination binding mismatch for {task}")
    terminated_at = _canonical_timestamp(
        termination.get("observed_at"), f"{evidence} lifetime termination observed_at for {task}")
    # A previous-boot termination is recorded on a later boot, whose clock
    # carries no ordering against the registration's boot.
    require(recovered or cause == "previous-boot" or
            _timestamp_at_or_after(terminated_at, registration_created),
            f"{evidence} lifetime termination time is invalid for {task}")
    require(wait is not None or termination.get("cause") == "previous-boot",
            f"{evidence} lifetime worker Wait is missing for {task}")


LIFETIME_LAUNCH_FIELDS = frozenset({
    "schema_version", "root_id", "task_id", "registration_sha256", "sequence",
    "pid", "process_start", "started_at",
})
LIFETIME_LAUNCH_OPTIONAL_FIELDS = frozenset({"pgid"})


def _canonical_lifetime_launch(launch: dict[str, object], *, label: str) -> dict[str, object]:
    """Project one launch onto task.LifetimeLaunchRecord's Go field order."""
    _exact_keys(launch, LIFETIME_LAUNCH_FIELDS, LIFETIME_LAUNCH_OPTIONAL_FIELDS, label=label)
    canonical = {
        "schema_version": launch["schema_version"],
        "root_id": launch["root_id"],
        "task_id": launch["task_id"],
        "registration_sha256": launch["registration_sha256"],
        "sequence": launch["sequence"],
        "pid": launch["pid"],
        "process_start": launch["process_start"],
    }
    if launch.get("pgid", 0) != 0:
        canonical["pgid"] = launch["pgid"]
    canonical["started_at"] = launch["started_at"]
    return canonical


def _account_lifetime_launch(used: int, launch: dict[str, object], *,
                             limit: int, label: str) -> int:
    """Add one launch's canonical Go record bytes like task.LifetimeLaunchCapacity.Add.

    The record must fit the control record bound and the set must stay within
    limit; a refused launch leaves the caller's total unchanged.
    """
    size = len(canonical_go_json(_canonical_lifetime_launch(launch, label=label)))
    require(size <= MAX_CONTROL_BYTES, f"{label} exceeds the control record bound")
    require(used + size <= limit, f"{label} exceeds the lifetime launch byte budget")
    return used + size


def _canonical_unlaunched_bytes(
        value: object, root: str, operation: str, owner_digest: str, deadline: str,
        label: str = "workspace unlaunched fence", *, owner_kind: str = "workspace") -> bytes:
    """Validate the typed no-native-start proof and marshal its Go bytes."""
    if not isinstance(value, dict):
        raise AcceptanceFailure(f"{label} is not an object")
    required = {
        "schema_version", "root_id", "task_id", "owner_kind", "owner_sha256",
        "deadline", "cause", "observed_at",
    }
    _exact_keys(value, required, label=label)
    require(type(value.get("schema_version")) is int and value["schema_version"] == 1 and
            value.get("root_id") == root and value.get("task_id") == operation and
            owner_kind in {"workspace", "inspection"} and
            value.get("owner_kind") == owner_kind and
            value.get("owner_sha256") == owner_digest and
            value.get("deadline") == deadline and
            value.get("cause") == "deadline-expired",
            f"{label} binding is invalid")
    deadline_value = _canonical_timestamp(value.get("deadline"), label + " deadline")
    observed = _canonical_timestamp(value.get("observed_at"), label + " observed_at")
    require(_timestamp_at_or_after(observed, deadline_value),
            f"{label} observed_at precedes deadline")
    canonical = {
        "schema_version": value["schema_version"],
        "root_id": value["root_id"],
        "task_id": value["task_id"],
        "owner_kind": value["owner_kind"],
        "owner_sha256": value["owner_sha256"],
        "deadline": value["deadline"],
        "cause": value["cause"],
        "observed_at": value["observed_at"],
    }
    return canonical_go_json(canonical)
