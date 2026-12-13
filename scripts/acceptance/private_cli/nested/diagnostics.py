"""Bounded, allowlisted evidence of why a nested task closed without an outcome.

A hosted runner keeps the private root, so a failed collection must carry its
own attribution in the uploaded receipt. Only presence, sizes, allowlisted
lifetime fields and code-owned cause identities leave the root: never record
bodies that may hold environment, credentials, paths or provider output.
"""

import json
import os
from pathlib import Path
import re
import stat

from scripts.acceptance.evidence.json_decoder import unique_object
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.lifetime.identity import MAX_LIFETIME_LAUNCHES
from scripts.acceptance.lifetime.identity import _lifetime_launch_sequences

# Control records share task.MaxControlRecordSize; only allowlisted fields of
# them are exported. The supervisor log is read as a bounded tail.
CONTROL_RECORD_LIMIT = 1024 * 1024
LOG_TAIL_LIMIT = 8 * 1024
IDENTITY = re.compile(r"[0-9a-f]{32}")
INT64_MAX = 2 ** 63 - 1
PROJECTION_LIMIT = 16 * 1024
CAUSE_LINE_LIMIT = 8
# Lines the guardian and its worker write through the shared lifetime cause
# diagnostic (log.LstdFlags prefix). Only identities in the producer's closed
# list are exported; errno and omission counts keep their numbers, and every
# other token is reported as a fixed marker so free text never leaves the root.
CAUSE_LINE = re.compile(rb"^[0-9]{4}/[0-9]{2}/[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2} "
                        rb"delegate: lifetime (guardian|worker) failed: causes=([^ ]{1,1024})$")
COUNTED_IDENTITY = re.compile(r"(?:errno|omitted):[0-9]{1,5}")
# Mirrors lifetimeGuardianSentinels in internal/app/lifetime_guardian_failure.go;
# a parity test keeps the two lists equal.
CAUSE_SENTINELS = frozenset((
    "task.ErrEvidenceFault", "task.ErrIdentityMismatch", "task.ErrInvariantFault",
    "task.ErrUncertainDurability", "task.ErrLockBusy", "task.ErrTerminalTask", "task.ErrInvalidTaskID",
    "task.ErrInvalidRootID", "task.ErrUnsupportedSchema", "task.ErrDuplicateKey", "task.ErrTrailingJSON",
    "task.ErrControlRecordTooBig", "task.ErrInvalidEnum", "task.ErrLifetimeUnlaunched",
    "lifetime.ErrInvalidRef", "lifetime.ErrInvalidLaunchRef", "lifetime.ErrUnsupported", "lifetime.ErrClosed",
    "lifetime.ErrScopeAbsent", "lifetime.ErrScopeExists", "lifetime.ErrNilContext", "lifetime.ErrNotEmpty",
    "lifetime.ErrConflictingSysProc", "lifetime.ErrUnverifiableLaunch", "guardian.ErrProofPending",
    "guardian.ErrRecoveryPending", "taskdir.ErrUnsupportedFilesystem", "taskdir.ErrLockOrderViolation",
    "taskdir.ErrLockNotHeld", "verifiedexec.ErrAdmittedExecutableChanged", "context.Canceled",
    "context.DeadlineExceeded", "os.ErrClosed", "io.EOF", "io.ErrUnexpectedEOF",
))
UNKNOWN_IDENTITY = "unknown"
UNRECOGNIZED_IDENTITY = "unrecognized"

TASK_ENTRIES = ("submit.json", "supervisor.ref.json", "provider.start", "provider.started.json",
                "provider.exit", "outcome.json", "result.txt", "publish.reject", "raw/stdout", "raw/stderr")
SCOPE_FIELDS = {"scope_kind": {"cgroup-v2", "process-group"}, "assurance": {"exact", "cooperative"}}
# Exact closed vocabularies from internal/task; a value outside them is dropped.
LIFETIME_FIELDS = {
    "intent.json": SCOPE_FIELDS,
    "registration.json": SCOPE_FIELDS,
    "worker.json": {},
    "worker-wait.json": {"result": {"success", "exit-error", "wait-error", "not-started", "absent"},
                         "exit_code": int,
                         "absence_proof": {"exact-worker", "previous-boot", "unregistered-disposed"}},
    "terminated.json": {"cause": {"completed", "budget", "requested", "recovery", "previous-boot", "output-silence"},
                        "launch_count": int,
                        "scope_empty": bool},
}
# Every open is pinned: links are never followed and a FIFO never blocks.
READ_FLAGS = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK
DIRECTORY_FLAGS = READ_FLAGS | os.O_DIRECTORY


def collection_failure_evidence(state, root_id, task_id):
    """Project one task's closure evidence; capture faults are reported, never raised.

    Both the task and the supervisor log are read beneath one pinned state
    descriptor, so a replaced state root cannot mix another root's evidence in.
    """
    if not all(isinstance(value, str) and IDENTITY.fullmatch(value) for value in (root_id, task_id)):
        return {"status": "unavailable", "reason": "identity_invalid"}
    state = Path(state)
    try:
        with _directory(state.parent, state.name) as root, _directory(root, "tasks") as tasks, \
                _directory(tasks, task_id) as task:
            identity = (root_id, task_id)
            evidence = {"status": "observed", "task_id": task_id,
                        "entries": {name: _entry(task, name) for name in TASK_ENTRIES},
                        "supervisor_causes": _supervisor_causes(root, task, identity)}
            evidence.update(_lifetime(task, identity))
        if len(json.dumps(evidence)) > PROJECTION_LIMIT:
            evidence["supervisor_causes"] = {"status": "omitted", "reason": "projection_limit"}
        return evidence
    except Exception as error:
        return {"status": "unavailable", "task_id": task_id, "reason": type(error).__name__}


class _directory:
    """A directory opened without following links, relative to a parent descriptor or path."""

    def __init__(self, parent, name):
        if isinstance(parent, _directory):
            self.fd = os.open(name, DIRECTORY_FLAGS, dir_fd=parent.fd)
        else:
            self.fd = os.open(os.path.join(parent, name), DIRECTORY_FLAGS)

    def __enter__(self):
        return self

    def __exit__(self, *_exception):
        os.close(self.fd)


def _entry(task, name):
    parent, _, leaf = name.rpartition("/")
    try:
        if parent:
            with _directory(task, parent) as directory:
                info = os.stat(leaf, dir_fd=directory.fd, follow_symlinks=False)
        else:
            info = os.stat(leaf, dir_fd=task.fd, follow_symlinks=False)
    except FileNotFoundError:
        return {"present": False}
    if not stat.S_ISREG(info.st_mode):
        return {"present": True, "kind": "not-regular"}
    return {"present": True, "bytes": info.st_size}


def _read_record(directory, name):
    """Decode one bounded control record, refusing duplicate or alias keys."""
    try:
        return json.loads(_read_bounded(directory, name), object_pairs_hook=unique_object)
    except AcceptanceFailure as error:
        raise ValueError("ambiguous record") from error


def _matches_identity(record, identity):
    return isinstance(record, dict) and (record.get("root_id"), record.get("task_id")) == identity


def _read_bounded(directory, name):
    """Read a regular control record of at most CONTROL_RECORD_LIMIT bytes from a pinned directory."""
    with os.fdopen(os.open(name, READ_FLAGS, dir_fd=directory.fd), "rb") as handle:
        if not stat.S_ISREG(os.fstat(handle.fileno()).st_mode):
            raise ValueError("not a regular file")
        data = handle.read(CONTROL_RECORD_LIMIT + 1)
    if len(data) > CONTROL_RECORD_LIMIT:
        raise ValueError("record exceeds read limit")
    return data


def _lifetime(task, identity):
    try:
        lifetime = _directory(task, "lifetime")
    except FileNotFoundError:
        return {"lifetime": {"present": False}}
    except OSError as error:
        return {"lifetime": {"present": True, "status": "unreadable", "reason": type(error).__name__}}
    with lifetime:
        return {"lifetime": {name: _lifetime_record(lifetime, name, fields, identity)
                             for name, fields in LIFETIME_FIELDS.items()},
                "launch_records": _launch_inventory(lifetime)}


def _lifetime_record(lifetime, name, fields, identity):
    try:
        record = _read_record(lifetime, name)
    except FileNotFoundError:
        return {"present": False}
    except (OSError, ValueError) as error:
        return {"present": True, "status": "unreadable", "reason": type(error).__name__}
    if not isinstance(record, dict):
        return {"present": True, "status": "unreadable", "reason": "not-object"}
    if not _matches_identity(record, identity):
        return {"present": True, "status": "unreadable", "reason": "task_identity"}
    projected = {"present": True}
    for field, allowed in fields.items():
        value = record.get(field)
        if allowed is bool:
            accepted = type(value) is bool
        elif allowed is int:
            accepted = type(value) is int and -65536 <= value <= 65536
        else:
            accepted = isinstance(value, str) and value in allowed
        if accepted:
            projected[field] = value
    return projected


def _launch_inventory(lifetime):
    """Count canonical launch records under the producer's bound while reading."""
    try:
        with os.scandir(lifetime.fd) as entries:
            sequences = _lifetime_launch_sequences("task", (entry.name for entry in entries),
                                                   limit=MAX_LIFETIME_LAUNCHES, label="launch inventory")
    except AcceptanceFailure:
        return {"status": "invalid"}
    except OSError as error:
        return {"status": "unreadable", "reason": type(error).__name__}
    return {"status": "observed", "count": len(sequences)}


def _cause_identity(token):
    if token in CAUSE_SENTINELS or COUNTED_IDENTITY.fullmatch(token):
        return token
    if token.startswith("unknown:"):
        return UNKNOWN_IDENTITY
    return UNRECOGNIZED_IDENTITY


def _supervisor_causes(root, task, identity):
    try:
        receipt = _read_record(task, "supervisor.ref.json")
    except FileNotFoundError:
        return {"status": "unavailable", "reason": "no_receipt"}
    except (OSError, ValueError) as error:
        return {"status": "unavailable", "reason": type(error).__name__}
    numeric = receipt.get("numeric_task_id") if isinstance(receipt, dict) else None
    if type(numeric) is not int or not 0 <= numeric <= INT64_MAX or not _matches_identity(receipt, identity):
        return {"status": "unavailable", "reason": "receipt_identity"}
    try:
        with _directory(root, ".supervisor") as supervisor, _directory(supervisor, "data") as data, \
                _directory(data, "task_logs") as logs:
            descriptor = os.open("%d.log" % numeric, READ_FLAGS, dir_fd=logs.fd)
    except FileNotFoundError:
        return {"status": "unavailable", "reason": "no_log", "numeric_task_id": numeric}
    except OSError as error:
        return {"status": "unavailable", "reason": type(error).__name__, "numeric_task_id": numeric}
    with os.fdopen(descriptor, "rb") as handle:
        info = os.fstat(handle.fileno())
        if not stat.S_ISREG(info.st_mode):
            return {"status": "unavailable", "reason": "not-regular", "numeric_task_id": numeric}
        handle.seek(max(0, info.st_size - LOG_TAIL_LIMIT))
        tail = handle.read(LOG_TAIL_LIMIT)
    causes = []
    for line in tail.splitlines():
        match = CAUSE_LINE.match(line)
        if match is not None and len(causes) < CAUSE_LINE_LIMIT:
            identities = match.group(2).decode("ascii", "replace").split(",")
            causes.append({"role": match.group(1).decode(), "causes": [_cause_identity(token) for token in identities]})
    return {"status": "observed", "numeric_task_id": numeric, "log_bytes": info.st_size, "lines": causes}
