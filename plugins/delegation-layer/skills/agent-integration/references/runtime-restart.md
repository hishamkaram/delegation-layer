# Supervisor runtime restart

An explicit runtime restart replaces a quiescent private daemon and its serving
resident without changing the root, full supervisor binding, configuration or
task history. It is separate from installation/configuration migration and
from `stop-owner`, which leaves the daemon running. Run it only with covering
authorization from the intended persistent user context outside task-owned
scope. It does not log in to a provider or establish provider readiness.

First inspect the existing root:

```sh
delegate supervisor status --runtime-restart --json
```

Ordinary `supervisor status` is unchanged. The opt-in response places a dated
`custody` observation (`available`, `unavailable` or `unknown`) and a canonical
`from_startup` token in `supervisor_control.runtime_restart`. Available custody
means restart custody is proven: either this resident owns the exact daemon's
original native Wait, or that Wait is still held by earlier residents of this
root whose serving was released (for example by `stop-owner`, an owner refresh
or an upgrade handoff) and the daemon's authenticated private endpoint proves it
is the recorded process. Custody is never transferred or adopted. In the second
case the restart, after the old daemon closes, also waits for every earlier
same-boot resident to exit before a successor may start. Available custody is
not root-wide quiescence, permission to restart, or a provider authentication
check. Unavailable custody with no retained operation also reports
`reason_code: "runtime_restart_custody_unavailable"`. Legacy owners without
this capability refuse before restart contact.
Runtime effects also require managed control-command ownership; an embedded
in-process control owner cannot provide the required crash-surviving lease.

Keep the original token before requesting any effect:

```sh
delegate supervisor restart --from-startup TOKEN --json
```

`TOKEN` is the returned canonical value, not a PID or task ID. Preserve the same
root selection on every command, including its exact explicit `--root` for
custom/historical work. Neither command initializes a missing root. Restart
rechecks the full queue and canonical task, inspection and workspace closure
under the actual bootstrap lock. Active, ambiguous or contended work refuses;
task publication or a free lock alone does not prove closure.

The retained operation has phases `requested`, `shutdown_pending`,
`daemon_closed`, `successor_accepted` and `ready`. The original resident must
actually close before an outside-born successor can start the daemon. Ready
requires the successor's recorded native birth, original Wait custody and
readiness; it is a completed handoff fact, not a provider result.

If the recorded successor is canonically proven closed and its daemon birth
was recorded, the same original token can recover that handoff. A recovery
resident rechecks canonical root-wide quiescence and the complete live daemon
queue before qualified shutdown. It proves the exact daemon and endpoint absent
before starting a replacement with its own real Wait custody. A live or
unresponsive owner, unknown birth, identity conflict or unreadable evidence does
not authorize replacement. A timeout is not proof of process closure.

The retained receipt keeps closed-successor witnesses through `ready`, until
ordinary supported receipt supersession. It allows at most 32 failed-successor
retirements per retained restart; record-capacity exhaustion also refuses before
shutdown or Start. These are recovery-state bounds, separate from task execution
budgets. Refusal preserves the original token and evidence; it does not evict
witnesses, choose a new token or invite an endless retry loop.

Exit `0` with `state: "restarted"` reports that completed handoff. Exit `3`
reports blocked/pending work: `retry_later` does not change the selected subject;
`repeat_same_restart` reconciles only the saved original token. Public errors
redact private paths. A proven natural shutdown-command rejection or failure
of the external control owner's actual Start keeps the operation pending. The
handled diagnostic remains local to the control error; public responses do not
include it. Missing installations and mixed storage, identity, configuration or
cleanup faults remain exit `1` with `stop_and_report`.

`supervisor_control.reason_code` can provide these fixed, path-free details:

| Reason | Meaning |
| --- | --- |
| `runtime_restart_pending` | A retained unfinished restart is fencing admission. |
| `runtime_restart_custody_unavailable` | Restart custody of the running daemon could not be proven, so no restart was requested and state was preserved. A pure refusal reports exit `1`, `state: "unavailable"`, `stop_and_report`; if another fault is joined to it, the reason stays but `state` is not `unavailable` and the command still exits `1` with `stop_and_report`. Preflight with `state: "restart_preflight"` and exit `0` also reports this reason when a restart would be refused. |
| `historical_owner_pending` | The old daemon closed, but an earlier released resident has not exited yet; repeat the same restart. |
| `successor_owner_pending` | Closure of the recorded successor owner is not yet proven. |
| `successor_birth_unknown` | The successor daemon birth is unknown; another Start is forbidden. |
| `successor_wait_custody_unknown` | Exact daemon Wait custody could not be established. |
| `successor_not_ready` | Successor daemon readiness could not be established. |
| `successor_retirement_limit` | The retained operation reached a recovery-state bound. |

A reason explains the observation; it grants no closure or mutation authority.
Keep the original token and follow `next_action`. Hard limits and independent
storage, identity or cleanup faults remain hard failures even when joined with
a pending observation. Raw private causes are not included in public output.

Each newly acquired bootstrap scope permits one graceful shutdown attempt for
the exact recorded old process. A fresh scope cannot acquire EX while an older
managed command still retains its lease. Repeat the original command to
reconcile a pending shutdown; never clear its fence or select another process.
A pending shutdown may persist until its underlying command fault is fixed.
A live but unreachable old daemon remains pending without another shutdown
attempt; investigate its availability before repeating the request.

After a lost reply, use only that original token. A completed retry returns the
same retained receipt without another Start. While an accepted successor is
still pending, reconcile from the same persistent user context used to establish
it; a different context is an identity conflict, not permission to replace it.
During a handoff, passive status
can name the new current resident; `operation_pending`/`repeat_original_restart`
means retain the original operation token instead of starting another restart.
Unknown Start/birth or an unretained stale token never permits replay or PID
adoption. Only the retained operation is observable; there is no unlimited
restart-history ledger. Preserve such refusals and the existing state.

A restart accepted through released earlier residents records
`historical_closure_required` in its retained receipt. Older strict readers
refuse such a receipt, so they cannot resume it without that closure check;
ordinary restarts omit the field.

New runtime records/publications are not supported by older strict readers.
Use a compatible installation for that state; no downgrade or state-file edit
repairs unreadable records. Other persisted records retain their own
compatibility requirements.

Existing 0.10 restart records remain readable. Ordinary restarts without retired
successors omit the new `retired_successors` field. Once a receipt contains that
field, released 0.10 strict readers refuse it, including after `ready`. Stay on a
compatible fixed version. Before a planned downgrade, that version must finish
the retained operation and safely supersede its receipt through a subsequent
clean restart or another supported completed-receipt lifecycle operation.
Never strip witnesses, restore stale live-root state or replace the root to
bypass this restriction. Existing tasks and accepted results keep their
original authority.
