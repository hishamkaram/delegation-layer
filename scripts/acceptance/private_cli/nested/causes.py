"""Allowlisted cause identities from a bounded private supervisor log tail."""

import re


CAUSE_LINE_LIMIT = 8
# Lines the guardian and its worker write through the shared lifetime cause
# diagnostic (log.LstdFlags prefix). Only identities in the producer's closed
# list are exported; errno and omission counts keep their numbers, and every
# other token is reported as a fixed marker so free text never leaves the root.
CAUSE_LINE = re.compile(rb"^[0-9]{4}/[0-9]{2}/[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2} "
                        rb"delegate: lifetime (guardian|guardian stage cleanup|worker) failed: causes=([^ ]{1,1024})$")
COUNTED_IDENTITY = re.compile(r"(?:errno|omitted):[0-9]{1,5}")
# These strings are stable log labels, independent of the producer's Go import
# aliases. Keep parity with lifetimeGuardianSentinels in internal/app/lifetimediag/causes.go.
CAUSE_SENTINELS = frozenset((
    "task.ErrEvidenceFault", "task.ErrIdentityMismatch", "task.ErrInvariantFault",
    "task.ErrLifetimeRecordConflict", "task.ErrStageCleanup",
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


def _cause_identity(token):
    if token in CAUSE_SENTINELS or COUNTED_IDENTITY.fullmatch(token):
        return token
    if token.startswith("unknown:"):
        return UNKNOWN_IDENTITY
    return UNRECOGNIZED_IDENTITY


def parse(tail: bytes):
    causes = []
    for line in tail.splitlines():
        match = CAUSE_LINE.match(line)
        if match is not None and len(causes) < CAUSE_LINE_LIMIT:
            identities = match.group(2).decode("ascii", "replace").split(",")
            causes.append({"role": match.group(1).decode(), "causes": [_cause_identity(token) for token in identities]})
    return causes
