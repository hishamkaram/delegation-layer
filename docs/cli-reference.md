# CLI reference

This page indexes local/remote task, device, schedule and Team commands and
owns operator supervisor configuration.
The packaged [command reference](../skills/agent-integration/references/command-reference.md)
is the shared syntax/default owner; [result handling](../skills/agent-integration/references/result-handling.md)
owns JSON decisions and exit codes.

## Synopsis

Use `delegate help` for the installed build's command surface. Use
`delegate help schedule create` or `delegate schedule create --help` for scoped
flags, types, defaults, required inputs, examples and relevant exits. Group help
lists its actions; leaf help shows their flags. Help writes stdout and exits `0`
without opening state or probing providers. An option-looking value remains a
value, and `--` ends option recognition; help does not bypass malformed lexical
input. Invalid requests keep exit `2` with scoped usage on the error stream.
`delegate-run` is the supervisor-owned worker and is normally invoked for you.

| Command | Shared reference |
| --- | --- |
| `tui` | [Terminal workbench, keys and TUI-specific exits](terminal-workbench.md) |
| `help [COMMAND [ACTION...]]` | Installed command tree and registered flags |
| `devices`, remote dispatch and `remote:ID` controls | [Remote workflow](remote-delegation.md) |
| `remote usage/retire`, remote `logs` ranges | [Storage and logs](remote-delegation.md#storage-and-explicit-retirement) |
| `dispatch` | [Flags, defaults, and review scope](../skills/agent-integration/references/command-reference.md#dispatch) |
| `providers`, `capabilities` | [Discovery](../skills/agent-integration/references/command-reference.md#providers-and-capabilities) |
| `models` | [Model and effort discovery](../skills/agent-integration/references/command-reference.md#choosing-models-and-effort) |
| `doctor` | [Optional passive installation/root/provider and advisory scheduler observations](../skills/agent-integration/references/command-reference.md#doctor) |
| `preflight` | [Static readiness](../skills/agent-integration/references/command-reference.md#checking-readiness) |
| `status`, `collect`, `logs`, `cancel` | [Observation and results](../skills/agent-integration/references/result-handling.md#observe-and-collect) |
| `attach` | [Watch, answer and guide a task live](../skills/agent-integration/references/attach.md), as a screen or as JSON |
| `continue` | [Exact-session continuation](../skills/agent-integration/references/continuation.md) |
| `recheck` | [Offline evidence recovery](../skills/agent-integration/references/result-handling.md#offline-recovery) |
| `reply`, `steer`, `events` | [Interaction](../skills/agent-integration/references/interaction.md) |
| `alerts show`, `alerts set` | [Question alerts](../skills/agent-integration/references/interaction.md#question-alerts) |
| `workspace`, `checkpoint` | [Workspaces and checkpoints](../skills/agent-integration/references/workspaces.md) |
| `teams register/update/delete/list/show`, `teams default show/set/clear` | [Team syntax and responses](../skills/agent-integration/references/command-reference.md#teams) · [Teams guide](teams.md) |
| `schedule create/list/show/pause/resume/delete` | [Saved recurring definitions](../skills/agent-integration/references/command-reference.md#schedules) |
| `schedule history`, `schedule execution` | [Passive execution history and evidence](../skills/agent-integration/references/command-reference.md#schedule-history-and-execution) |
| `schedule health`, `schedule policy` | [Schedule reliability and quota policy](../skills/agent-integration/references/command-reference.md#schedule-reliability) |
| `scheduler serve/status/stop/migrate`, `scheduler run` | [User-started host and compatibility runtime](../skills/agent-integration/references/command-reference.md#scheduler-runtime) |
| `result read` | [Bounded committed local answers](../skills/agent-integration/references/command-reference.md#result-read) |
| `result save` | [Complete verified local answer export](../skills/agent-integration/references/command-reference.md#result-save) |
| `context`, `resolve`, guarded `result read`, `origin` | [Guarded local connector contract](connector-contract.md) |
| `gateway connect/status/doctor/serve/disconnect`, `gateway workspace`, `gateway service` | [Gateway login, workspace approvals and per-user service](gateway-connect.md) |
| `filesystem scopes/list/read/inspect/git` | [Bounded filesystem observations](connector-contract.md#read-only-filesystem-observations) |
| `gateway upgrade --preview [--observe-invocation \| --observe-progress]` / `--accept-execution-policy-removal [--resume-retained-current]` | [Existing-profile upgrade, passive facts and constrained recovery](gateway-connect.md#native-root-and-profile) |
| `gateway repair-context` | [Explicit root context repair](#root-context-repair) |
| `upgrade` | [Installation, task policy and recovery](#installation-upgrades) |
| `supervisor status/ensure-owner/migrate/restart` | [Operator recovery](#supervisor-recovery) |
| `settle ID [--kind task|inspection] --prepare/--confirm` | [Human maintenance permission](#human-maintenance-permission) |
| `tasks prune --older-than AGE [--apply]` | [Task history retention](#task-history-retention) |

Remote handles use the supported controls in the [remote workflow](remote-delegation.md#observe-reconnect-and-collect).
A local command in this index does not imply support for `remote:ID`.

Global paths must be absolute. Ordinary commands omit `--root`; the CLI owns
the default state location. Agents and manual commands under the same native
user/configuration context share it from any project directory:

| Host | Default state root |
| --- | --- |
| macOS | `~/Library/Application Support/delegation-layer` |
| Linux | `$XDG_CONFIG_HOME/delegation-layer`, or `~/.config/delegation-layer` when unset |

`--cwd` selects a task's project workspace, not its state root. Changing the
native user/configuration context can change the default.
`--pueue-config ABS` or `DELEGATE_PUEUE_CONFIG` selects an external compatible
supervisor for advanced integrations.

### Advanced: explicit and historical roots

Use `--root ABS` only for an intentional separate store or an existing task's
recorded nondefault root. Keep that exact root for its schedules, task controls,
collection and continuation. A custom root must stay outside provider-writable
workspaces. Existing roots and RootIDs remain in place; Delegate does not search
for, adopt or move historical state.

**Upgrading old integrations:** update the installed skill/plugin through the
[normal installation path](installation.md) and check the active
[routing guidance](agent-routing.md#activation-and-status), including any older
personal skill that takes precedence. Corrected ordinary skill commands omit
`--root`; exporting `DELEGATE_ROOT` no longer changes those commands. The CLI
does not use that variable to select its default. If you intentionally used a
nondefault root, supply its old absolute path explicitly for every operation on
that work. For example, replace `OLD_ROOT` with that recorded path:

```text
delegate --root "OLD_ROOT" schedule history SCHEDULE_ID --json
delegate --root "OLD_ROOT" collect TASK_ID --watch 0s --json
delegate --root "OLD_ROOT" scheduler serve
```

## Scheduler hosting

The [scheduler reference](../skills/agent-integration/references/command-reference.md#scheduler-runtime)
owns command syntax and timing/budget behavior. Check `delegate help` for the
installed build's commands.

For the complete save/start/readiness/result/stop walkthrough, use
[getting started](getting-started.md#recurring-tasks), including the older-build
path when help lists only `scheduler run`. The host controls below require a
build that provides them.

The user starts one foreground host per execution root in an independent
terminal or tmux pane and leaves it running:

```text
delegate scheduler serve
```

Explicit user-started `serve` initializes an absent base store and scheduler
database, preserving any existing root identity. It can become ready with zero
definitions, before the first `schedule create`. A later create from another
project directory uses that same default store without restarting the host;
each definition keeps its own `--cwd`. An intentional explicit `--root` has the
same startup behavior. Invalid, unreadable, corrupt or incompatible existing
storage fails explicitly rather than being replaced. If another initializer
holds the scheduler owner lease, startup reports busy; rerun after it finishes.
A normal start uses this root's saved [automatic retention](#automatic-retention)
choice, if any. A temporary age applies only to the session.

That host manages every schedule in the root and restarts its scheduler child
after unexpected exits using bounded backoff. If the host or pane ends, or the
machine reboots, the user must run the command again. Independent launch is the
user's responsibility. The guard checks an explicit Delegate task-scope marker
and native Linux cgroup evidence; it does not reconstruct guardian ancestry.
An absence of those positives is not proof of independent placement.
An agent must never start the persistent host inside its own bounded task.
Delegate does not install an OS service or start a detached host automatically.

Create/resume save the definition and its ID, then check for a compatible live
host. Whenever `schedule.saved: true` is returned, retain that ID on any exit
code. Without a host, exit `3` reports `schedule.saved: true` and
`scheduler.next_action: start_required`, retaining the same ID and exact
`scheduler.serve_command` JSON argv array. Give that array intact to the user;
do not create the definition again. Host readiness does not prove an occurrence
ran. See [definition and host results](../skills/agent-integration/references/result-handling.md#schedule-definition-and-host-results).
Human output also prints JSON argv after `run independently (argv):`; preserve
argument boundaries, including spaces, instead of joining it into an unquoted
shell command.
Temporary host unreachability after saving returns exit `3` with pending
observation guidance and no top-level `error`. An owner-reported
`scheduler.fault: true` identifies a permanent host fault: create/resume return
exit `1` while retaining `schedule.saved: true` and the ID. A diagnostic string
or degraded state alone does not establish that fault.

`scheduler status`, `schedule list`, `schedule history` and `schedule execution`
are passive: they do not initialize missing storage or start a host. Missing
schedule storage lists as empty; history/execution report not-found.
`scheduler stop` fences stopped intent and joins
the child and accepted control work before completing. The host keeps responding
to status/stop while it waits for its child and any prior execution owner. It
records a closure witness after execution ownership is free and before releasing
host ownership; completed stop requires that witness and exact host absence.
Acceptance alone, timeout or host death before the witness is not completion.
Authenticated `stop_accepted: true` remains true if later readback fails; report
the accompanying fault too. Already admitted tasks retain their own supervisors
and budgets.

`scheduler run` requires existing base and scheduler storage and does not
initialize either. It remains the compatibility foreground runtime without
automatic child restart. Its current generation appears as `scheduler.state: foreground`,
even after an older managed host stopped. `scheduler stop` does not terminate
that invocation: it reports `stop_accepted: false` and
`next_action: stop_foreground_runtime`. The user ends it in its original pane
with Ctrl-C; prefer `scheduler serve` for managed recovery. History and execution
inspection work with the host stopped.
Before readiness, every current saved definition is checked for compatibility.
An incompatible definition leaves the host degraded and stops automatic child
restart for that fault; report it while retaining the saved IDs.

Executing schedules requires the automatic managed worker. Use colocated `delegate`
and `delegate-run` binaries from the same build and omit the advanced `--runner`
override; see the [scheduler requirement](../skills/agent-integration/references/command-reference.md#scheduler-runtime).

### Optional legacy OS hosting

The existing manual service setup for `scheduler run` remains an operator option
outside the new user-started host path. It is not installed or enabled by
Delegate. The acceptance driver's optional `--hosting service` mode selects this
legacy path; its default `managed-host` mode uses the foreground host without an
OS service manager. See [native scenarios](contributing.md#native-and-cli-scenarios)
for coverage requirements and evidence limits.

An operator's service host must stop the scheduler process without terminating
its independently supervised tasks. For orderly stop on systemd 255, use `Delegate=yes`,
`ExitType=cgroup`, `KillMode=process`, `SendSIGKILL=no`, `TimeoutStopSec=infinity`
and `Restart=no`. Request `systemctl --user --no-block stop UNIT` while its main
process is live. The scheduler exits, while the unit can stay `deactivating`
until its independent tasks and private supervisor exit; restarting that unit
waits behind the outstanding stop. This is not a guarantee for host crashes or
forced teardown. See [systemd service lifetime](https://www.freedesktop.org/software/systemd/man/255/systemd.service.html#ExitType=).
A macOS LaunchAgent runs in the logged-in user's `gui/UID` domain with
`AbandonProcessGroup=true` so independent process groups survive.
For this legacy path, service stop joins pending admissions and
control work without a shutdown-time guarantee. An already accepted admission
may finish during stop; the service does not wait for every admitted task to finish.
Restart by starting the same command with the same root after its previous
owner exits. The service uses persisted definitions and occurrence identities;
it does not replay missed appointments. See the
[runtime policies](../skills/agent-integration/references/command-reference.md#scheduler-runtime).
History and execution inspection do not require stopping or starting the service.
Provider settings/accounts remain owned by the user and provider CLI.

### Scheduler upgrades

For managed installations, [choose a task policy](installation.md#updates)
before updating. Delegate pauses compatible `serve` hosts, keeps schedule
definitions and resumes active hosts with the selected release. Previously
paused schedules stay paused. Check `schedule health` for later occurrences.

For legacy hosts, including a transition from raw `run` to `serve`, use
stop-update-restart before replacing binaries.

1. Keep the exact execution root and saved IDs. For a managed `serve` host,
   request `delegate scheduler stop --json` and wait for confirmed
   completed host/child shutdown and the foreground command to exit. Acceptance
   alone or exit `3` is pending. For a foreground `scheduler run`, press Ctrl-C
   in its original terminal/tmux pane and wait for exit; older run-only builds
   have no host stop command. For optional legacy OS hosting, stop `run` through
   that host and wait for its previous scheduler owner to exit. Preserve
   independently admitted tasks and their supervisors/budgets. For an
   intentional nondefault root, pass its exact `--root ABS` throughout.
2. Only then update the CLI and colocated `delegate-run` to the same new build,
   including the executable/command used by any legacy service host. This order
   applies to `brew upgrade hishamkaram/tap/delegation-layer` and every other
   installer. Replacing a live managed host's executable can make its next
   child restart fail permanently with `incompatible_build`.
3. Check the upgraded build's `delegate help`. Have the user start
   `delegate scheduler serve` independently when available, or
   foreground `scheduler run` if that remains the supported surface, with the
   same root and intended native user context. An operator retaining legacy OS
   hosting restarts that service instead. Use the
   [walkthrough](getting-started.md#recurring-tasks) to check readiness where
   supported and actual occurrence evidence.
4. Create definitions using newly supported fields, including Team targets,
   only after the compatible scheduler restart.

Old binaries strictly reject the new saved request fields. Mixed-version
rolling readers are unsupported: do not keep an old scheduler reading new
targeted definitions. The upgraded runtime preserves existing definitions;
no task JSON is rewritten. Legacy hosts require an explicit restart. See
[scheduled Members](teams.md#scheduled-members-and-upgrades) for catalog identity
and latest-default behavior.

## Dispatch

See [dispatch](../skills/agent-integration/references/command-reference.md#dispatch)
and the canonical [manual example](../skills/agent-integration/examples/read-only-task.md).

### Resource check

See [admission results](../skills/agent-integration/references/result-handling.md#task-creation)
for caller decisions and [architecture](architecture.md#fresh-admission-resource-check)
for signals and limits.

## Teams

See the [Teams guide](teams.md) for CLI-managed SQLite configuration, scope,
validation versus availability, revisions and optional project defaults.
The packaged reference owns [management syntax](../skills/agent-integration/references/command-reference.md#teams),
[explicit Member targeting](../skills/agent-integration/references/command-reference.md#using-a-member),
and [admitted task inspection](../skills/agent-integration/references/command-reference.md#team-task-context).
No-Team delegation requires no catalog setup.

## Managed Git workspaces

See [workspace commands and capture](../skills/agent-integration/references/workspaces.md).

## Git checkpoints

See [checkpoint guidance](../skills/agent-integration/references/workspaces.md#git-checkpoints)
and [checkpoint responses](../skills/agent-integration/references/result-handling.md#checkpoint-results).

## Preflight and continuation

See [static readiness](../skills/agent-integration/references/command-reference.md#checking-readiness)
and [continuation](../skills/agent-integration/references/continuation.md).

## Providers and runtime compatibility

See [catalog/capability facts](../skills/agent-integration/references/command-reference.md#providers-and-capabilities)
and [provider differences](providers.md).

## Models (implemented)

See [model discovery](../skills/agent-integration/references/command-reference.md#choosing-models-and-effort)
and [scoped model guards](connector-contract.md#scoped-model-discovery). Native
owns provider/model/effort/permission/budget validation and defaults. Discovery
is advisory; an explicit model ID need not appear in a catalog. Native budgets
must be chosen explicitly as a positive duration or `unlimited`; there is no
new-task budget default. Gateway connection and
workspace approval save routing, not execution-policy defaults.

## Filesystem and guarded continuation

Use [filesystem observations](connector-contract.md#read-only-filesystem-observations)
for strict request files, bounded pages/bytes and lossless names. Use
[guarded Native continuation](connector-contract.md#guarded-native-continuation)
for successor IDs and fresh origins. Historical project-token SHA guards compare
saved task bindings; they do not authorize fresh admission. Gateway
preparation and current-read support are negotiated separately. These source
contracts do not establish cloud or installed-provider acceptance.

## Native read and Gateway access commands

Use [current observation and the read inventory](connector-contract.md#current-task-observation-and-read-inventory)
for `status --observe-only`, root-guarded `task-read` and closed `native-read`.
Their reads preserve Native evidence and never adopt tasks or run repair.

Gateway filesystem/cwd access is managed through the profile owner:

```sh
delegate gateway access show --json
delegate gateway access set unrestricted --json
delegate gateway access set workspaces --json
delegate gateway access migrate --json
delegate gateway access migrate --adopt-unrestricted --accept-execution-policy-removal --json
```

New profiles default to unrestricted; reconnects and ordinary migration preserve
saved access. Workspace restriction is an explicit routing choice, not an OS
sandbox or execution-permission ceiling. Profile adoption does not enable Native
root features or change existing task permissions. See
[device paths and permission defaults](connector-contract.md#device-paths-and-native-permission-defaults)
and [Gateway setup](gateway-connect.md).

## Capabilities

See [capabilities](../skills/agent-integration/references/command-reference.md#providers-and-capabilities).

## Interactive tasks

[Live tasks](live-tasks.md) is the guide for a person. For the commands, see
[interaction](../skills/agent-integration/references/interaction.md) and
[how the mode is chosen](../skills/agent-integration/references/interaction.md#how-the-mode-is-chosen).
Scripts and other callers that nobody watches should pass `--interactive=false` now:
see [when nobody will answer](../skills/agent-integration/references/interaction.md#when-nobody-will-answer).
`delegate alerts` owns the [question alerts](../skills/agent-integration/references/interaction.md#question-alerts).

## Observation commands

See [observation](../skills/agent-integration/references/result-handling.md#observe-and-collect).
To follow one task as it works, see [attach](../skills/agent-integration/references/attach.md).

## Offline evidence recheck

See [offline recovery](../skills/agent-integration/references/result-handling.md#offline-recovery).

## JSON responses and exit codes

See [task control responses](../skills/agent-integration/references/result-handling.md#task-control-response)
and [exit codes](../skills/agent-integration/references/result-handling.md#exit-codes).
Team management uses its own [typed envelope and exits](../skills/agent-integration/references/command-reference.md#teams);
task responses can include [persisted Team context](../skills/agent-integration/references/command-reference.md#team-task-context).

### Required provider options

See [required options](../skills/agent-integration/references/command-reference.md#providers-and-capabilities).

## Task history retention

`tasks prune` is the only supported way to remove local task history. Never
delete, move or edit directories under the state root by hand; that is not a
recovery step for a timeout, an upgrade or a slow scan.

```sh
delegate tasks prune --older-than 30d --json
delegate tasks prune --older-than 30d --apply --json
```

`--older-than AGE` is required: one positive whole number of days, hours or
minutes (`30d`, `12h`, `90m`). The invocation fixes one cutoff; a task qualifies
only when its canonical closure time is strictly before it. File times are not
used. The command takes no operands, refuses `--pueue-config` and `--runner`,
and never initializes a root: an uninitialized root reports
`state_root_not_initialized` with `next_action: check_root`.

Without `--apply` the command is a passive preview. It creates no lock, record,
memo or directory, never activates retention and reports what an apply would
retire. With `--apply`, each batch of at most 32 tasks (about 2 seconds, a
target rather than a guarantee) holds the root bootstrap lease, takes a fresh
queue snapshot and re-proves every task under its own exclusions before
retiring it. Admissions and the scheduler proceed between batches. After the
last batch, retired directories are removed in batches with the same count and
time bounds, each under the bootstrap lease.

Manual cleanup is a one-time operation. Every apply, manual or automatic,
takes one exclusive lock on the task root before inventory and holds it
through reclamation and cleanup. A second apply on the same root does no
work and does not queue. A competing manual apply returns `retention_busy`,
exit `3` and `rerun_prune`. Wait for the active cleanup to finish and retry.
An automatic attempt reports a skip. A lock acquisition failure
(`retention_lock_failed`) or failed resource release
(`retention_cleanup_failed`) is a fault. Stop and report it, even if the
other attempt was busy. Never delete the lock file. Independent older
versions that ignore this lock can still overlap. Finish any such cleanup
and stop older scheduler hosts before running a newer writer on that root.

At the start of every retirement and removal batch, while it holds the
bootstrap lease, `--apply` reads the root's private supervisor transition
records: an unfinished supervisor migration, bootstrap, prepared or
interrupted upgrade, runtime restart or identity publication. When one is
pending, the batch changes nothing and the command stops with
`reason_code: runtime_transition_pending`, `next_action: rerun_prune` and exit
`3` (exit `1` with `stop_and_report` instead when the run already recorded a
fault); rerun after the transition finishes. Work completed by earlier batches
remains. When those records cannot be read, the command stops with
`control_fact.reason_code: runtime_transition_unobserved` and
`next_action: stop_and_report`, exit `1`. A root without a bootstrap lock file
is pruned without this lease and check; its queue is then unobserved, so no
task is eligible.

Only local tasks whose every fact is positively proven are eligible: canonical
native closure with a committed or rejected outcome or with no seal and no
outcome, or a never-started task with a permanent launch refusal. Each other
examined task is refused with exactly one reason:

| Reason | Meaning |
| --- | --- |
| `too_recent` | Closed at or after the cutoff. |
| `closure_unproven`, `owner_busy` | Closure is not proven, or another owner holds the task. |
| `collect_required` | Sealed evidence is not published yet; collect it first. |
| `publication_invalid`, `namespace_refused` | Malformed or contradictory publication, or a namespace-refused ID. |
| `gateway_origin`, `remote_dependency`, `workspace_bound` | Gateway-origin, remote or managed-workspace tasks are kept. |
| `session_release_pending`, `session_release_mismatch` | A continuation claim is unreleased, or its release is not a valid terminal proof. |
| `queue_row_present`, `custody_pending`, `schedule_unresolved` | A queue row, custody work or an unfinished schedule occurrence still names the task. |
| `queue_unobserved`, `custody_unobserved`, `schedule_unobserved` | That owner could not be read passively; absence is not assumed. |
| `facts_incomplete` | A required fact is unknown. |

If a publication or session witness cannot be read, the command reports
an evidence fault and preserves the task. Inspect the named evidence and
restore read access before retrying. A malformed publication or a verified
release mismatch instead counts as a refusal.

The command probes the root's existing private supervisor without starting,
recovering or repairing it. When it is not running or not observable,
`queue_observation` is `unavailable` and every otherwise eligible task is
refused `queue_unobserved`, as is every otherwise eligible task bound to an
external supervisor. `--apply` takes one snapshot per batch and reports the
weakest snapshot among batches that examined a task. The scheduler store is opened read-only: an absent store has
no occurrences, and an unreadable store reports `schedule_unobserved`.

**One-way root activation.** After proving a task eligible, manual and
automatic cleanup enable `task-retention-v1` before writing the first retirement
record. An interruption can leave the feature enabled even with zero retired
tasks. Preview and runs that find no eligible tasks do not enable it.
Once enabled, versions without support refuse the root as an unsupported schema.
Use a compatible Delegate version even if the run stopped before retiring a task.
Activation requests the exclusive maintenance lease without waiting. A busy
lease reports `control_fact.reason_code: maintenance_busy` with
`next_action: rerun_prune`. Other activation failures report
`retention_activation_failed` with `stop_and_report`.

Retirement commits a create-once retirement record, then moves the task
directory out of the task namespace; a rerun completes an interrupted
retirement. The task ID is consumed forever:

- `status` exits `1` with `history: "pruned"`, a `retirement` synopsis
  (`closure_kind`, `publication`, `closed_at`, `retired_at`) and
  `control_fact.reason_code: task_pruned`, `next_action: none`. Delegate no longer
  reads anything of the task: outcome, payload, logs, questions, messages, alert
  records or text that a person wrote but did not send. This state does not prove that
  the files are deleted. `refusals` and `cleanup_pending` below report what a run left.
- `collect`, `logs`, `cancel` and other task commands on that ID report `task_pruned`
  with `next_action: none`; `wait` reports `failure.code: task_pruned` and no
  `wait.tasks` summaries.
- `dispatch` with that explicit ID returns `failure.code: task_pruned`, and
  `continue --task` with it returns `predecessor_pruned`; both have
  `task_record: not_created`, `next_action: correct_request` and exit `1`.
  This includes a predecessor retired while its `continue --task` or
  `dispatch --resume-task` is still in admission inspection, when the
  inspection worker itself observed the retirement. If inspection failed for
  another reason, the original inspection failure is reported. A
  retained successor of a retired task stays continuable.
- `schedule execution` reports `local_evidence.provenance: retirement_record`,
  `task_presence: pruned` and `next_action: none`. Its `closure` is the
  closure recorded at retirement, with `closed: true`. History listings omit
  retired tasks.

The JSON response has `command: "tasks"` and a `prune` object:

| Field | Meaning |
| --- | --- |
| `mode`, `cutoff` | `preview` or `apply`; the fixed UTC cutoff. |
| `counts` | `examined`, `eligible`, `retired`, `reclaimed`, `cleanup_pending`, `refused`, `faulted` for this invocation. |
| `refusals` | Count by refusal reason. |
| `bytes` | `logical_candidates` (preview) and `logical_retired` (apply). |
| `queue_observation`, `schedule_observation` | `observed`, `absent` (schedule only) or `unavailable`. |
| `complete`, `interrupted`, `next_action` | Whether the run finished, including any required reclamation batches, and what to do next. |
| `reason_code` | Why mutation stopped before completion without an interruption or fault: `retention_busy`, `runtime_transition_pending` or `bootstrap_lock_unavailable` (automatic retention only). Omitted otherwise. |
| `faults`, `faults_truncated` | Up to 20 `task_id`/`reason_code` entries. |
| `cleanup_pending_reasons` | Count of retired entries still awaiting removal, by reason. |

Without `--json`, the command prints one `prune mode=… cutoff=… complete=…
interrupted=… examined=…` summary line with every count, the byte totals, `queue=`,
`schedule=` and any `reason_code=` and `next_action=`, then one `refused reason=… count=…` line per
reason and one `fault task_id=… reason_code=…` line per listed fault.

Byte totals are logical file sizes, not the space the filesystem frees.
`cleanup_pending` counts retired directories not yet removed, including those
left by an interrupted or stopped `--apply`. Reason `busy`, which also covers
entries left when another owner held the maintenance or task-namespace lease
during removal, is removed by a later `--apply`. `retirement_record_missing`,
`retirement_record_unreadable`, `identity_mismatch` and `unrecognized_entry`
entries are preserved for inspection and also reported as faults.

| Exit | Meaning |
| --- | --- |
| `0` | Every task was examined. Refusals are data, not errors. |
| `1` | A task's evidence could not be assessed (`evidence_fault`, `durability_uncertain`, `size_unreadable`), a retirement conflicts (`retirement_conflict` or a preserved cleanup entry), or the command failed. `control_fact` names the first fault; follow `next_action`. With `--apply`, a `durability_uncertain` retirement means that run deletes nothing: the task may already be in the trash even if its move could not be confirmed, and a later `--apply` proves its retirement before deleting it. A `size_unreadable` fault does not hold back deletion: `--apply` can report it for a task it already retired and then deleted in the same run. Preview continues with later tasks after a size fault. Each affected task counts once in `examined`. A preview changes nothing. An interrupted or stopped run that already recorded a fault also exits 1, with `interrupted: true` when interrupted and `next_action: stop_and_report`. |
| `2` | Invalid request. |
| `3` | The run stopped without a recorded fault (`next_action: rerun_prune`). An interrupt sets `interrupted: true` (Ctrl-C, `SIGTERM` or `SIGHUP`). A supervisor transition (`reason_code: runtime_transition_pending`) can stop a reclamation batch even after all tasks were examined. Completed retirements remain. Rerun the same command to resume. |

### Automatic retention

Automatic cleanup is off on a new root. It runs only while the scheduler host
serves. It permanently removes eligible history. Preview with
`delegate tasks prune --older-than 30d --json` first. A manual preview or
apply never changes automatic settings, deadlines or pauses.

Choose one command when starting the host. These examples use 30 days.
`AGE` uses the same syntax as `tasks prune --older-than`.

| Start the host with | Effect on this root |
| --- | --- |
| `delegate scheduler serve` | Use the saved policy if present. Otherwise leave automatic cleanup off. |
| `delegate scheduler serve --retention-older-than 30d` | Use a temporary policy for this session. The next ordinary start uses the previous saved choice, if any. |
| `delegate scheduler serve --retention-older-than 30d --save-retention` | Save this age for future starts. Saving an equivalent age again preserves the deadline unless explicitly reactivating a faulted policy. |
| `delegate scheduler serve --disable-retention` | Clear the saved choice and start with automatic cleanup off. Existing retirements remain permanent. |

Only `scheduler serve` accepts these flags. Saving requires an age. Disabling
excludes both age and save. Stop an existing host before starting one with
different settings. Never change settings during an upgrade handoff.

A fresh temporary session or a newly selected saved age makes the first
pass due at host startup. Cleanup can begin before the scheduler reports
`ready`. During a managed upgrade, the replacement host defers any due
pass until the handoff finishes.

After a confirmed completed, skipped or interrupted pass, the next
pass is due 24 hours after it finished. The host checks the wall clock at
least hourly and runs once if overdue after sleep. Stopping the host cancels
and joins active work. A managed upgrade preserves the current session's
choice and progress, even when temporary and saved ages match. An older
handoff containing only an age can request temporary cleanup. It cannot
save an age. An upgrade never requests a cleanup as a prerequisite.

The host runs the same transaction as `tasks prune --older-than AGE --apply`.
It requires the bootstrap lease. A missing lease (`bootstrap_lock_unavailable`),
a pending transition or retryable contention such as `maintenance_busy` or
`retention_busy` can skip a pass. If the queue cannot be observed, affected
tasks are refused with `queue_unobserved`. Check counts even on a completed
pass. The same [one-way activation](#task-history-retention) applies before the first
retirement record.

Each run writes one stderr line, `delegate: task retention outcome=…
retired=… reclaimed=… refused=… cleanup_pending=… faulted=…`, with any
`reason_code=` and `next_action=`. Human status prints a `retention state=…`
line. Inspect `delegate scheduler status --json` for the host's `retention` object.

| Field | Meaning |
| --- | --- |
| `state` | `disabled`, `idle`, `running`, `paused`, `unsupported` (older host) or `unknown` (unconfirmed observation). |
| `source` | `disabled`, `temporary` or `saved` when known. An older host can report an age without a source. |
| `older_than`, `next_due_at` | Effective age when known and earliest next UTC run when idle. |
| `last_run` | Latest reported `started_at`, `finished_at`, `cutoff`, `outcome` (`completed`, `skipped`, `interrupted` or `fault`), `reason_code`, `next_action`, `counts` and `refusals` when available. |
| `reason`, `next_action` | Why the current host paused or why status is unknown. A pause takes precedence over a retryable last run. |

A managed handoff carries a pause into the replacement session, including a
pause that arose while the old host was stopping. If the old host disappears
before it can confirm a safe handoff, the scheduler can become ready while
automatic cleanup stays paused. Check the retention status even if the
upgrade finished.

If the scheduler cannot confirm the retention handoff during preparation,
the upgrade stops before canceling tasks. The previous host can restart
its scheduler child after verifying the return to the original installation.
Automatic cleanup stays paused. Follow the
[handoff recovery steps](troubleshooting.md#scheduler-installation-and-upgrade-observations)
before attempting another upgrade.

A temporary fault pauses the session. A recorded fault in a saved policy
stays paused across ordinary restarts. For `review_and_reenable_retention`, inspect the fault,
correct its cause, preview the affected history and explicitly save the
desired age again on a fresh start. A manual cleanup cannot reset the pause.

| Reason | What to do |
| --- | --- |
| `retention_start_unconfirmed`, `retention_finish_unconfirmed` | The host could not verify the start or completion record. Follow `review_retirement_evidence`. Check the prior run and retirement evidence before changing anything. If an unfinished saved start remains, explicitly disable it before saving again. |
| `retention_observation_unconfirmed` | The host could not confirm a preflight result. It pauses without a new deadline. Stop and report the storage or lock fault before restarting. |
| `retention_policy_invalid`, `retention_policy_unavailable`, `retention_policy_write_unconfirmed` | Policy validation, reading or publishing failed. Preserve the records, stop and report the failure. Never assume a requested change took effect. |
| `retention_handoff_conflict` | The handoff evidence conflicts with the requested session. Preserve the operation and report it. |
| `retention_upgrade_unverified` | The host could not verify upgrade progress or the previous session's final cleanup state. Stop and report it. Inspect `delegate upgrade --status --json` and the last retention result. Do not start a replacement cleanup. After review and completion of any pending upgrade, an ordinary scheduler start uses the saved policy and its last confirmed finish. |
| `retention_root_mismatch`, `retention_root_unavailable` | The task store differs from the host's pinned root or its identity could not be checked. Stop and report the root failure. |
| `retention_unobserved`, `retention_report_invalid` | Retry scheduler status for an unavailable observation. Stop and report an invalid response. |
| `retention_run_failed` | The run failed. Inspect the failure and follow the host's action before reactivation. |
| `retention_report_failed` | The host could not write the summary to stderr after the run. Check the host's stderr destination and which tasks were already retired before following the host's recovery action. |

## Supervisor recovery

### Installation upgrades

Agents use the [delegate-upgrade workflow](../skills/delegate-upgrade/references/workflow.md)
for planned updates and interrupted installation handoffs. The CLI contracts
below define supported commands and response semantics.

#### Managed activation

Use `delegate upgrade --status --json` to inspect the pending operation or
the stored default. Saving a default does not start an update. Use
`delegate upgrade` to apply an available release or resume the recorded
change. Use the original package manager to fetch a newer global npm package
or Homebrew formula.

Keep the first failure report. `reason_code` identifies the failure and
optional `detail_code` narrows a broader reason. For example, an archive
with the wrong digest can return `release_verification_failed` with
`release_archive_checksum_mismatch`. Human output labels these fields
`Reason` and `Detail`. Additional failures can appear in the message.
A diagnostic does not authorize a retry. Follow `next_action` and the
[recovery guidance](troubleshooting.md#interrupted-installation-update).

| Task policy | Effect on an actual replacement |
| --- | --- |
| `cancel` (default) | Request cancellation of running and queued tasks after fencing new work. Require closure before activation. |
| `wait` | Fence intake and let admitted work finish. Waiting does not turn into cancellation. |
| `ask` | Show counts and prompt before disruption. Without an answer, leave work running. |
| `manual` | Keep the offer pending. Finish or cancel the work yourself, then run `delegate upgrade --continue`. |

Use one of `--tasks=POLICY` for this update, `--ask` for interactive choice
or `--set-default POLICY` for future updates. The installation includes all
its registered roots. Explicit `--root ABS` adds that root without limiting
the operation to it. Close independent producers targeting the same endpoint.
An installer handoff can carry `--keep-tasks`: it turns `cancel` into `wait`
and leaves every other choice. The first start through `delegate tui` uses it.
Run outside Delegate-owned tasks. Use the GUI login session on macOS.

`--json` reports `state`, an optional `operation_id`, `phase`, selected task
policy, versions, requested stops and any `reason_code` or `next_action`.
Exit 0 includes `saved`, `idle`, `current` and `ready`. Only `ready` reports
completed activation. A stop request does not prove a task was terminated.
Exit 3 means a choice or recovery remains pending. Exit 1 can mean a blocked
preflight or a restored predecessor. Keep the same operation and investigate
[the recorded stage](troubleshooting.md#interrupted-installation-update).
Cancellation cannot be reversed. Previously inactive services stay inactive.

For an offer, `upgrade --status` checks the default Gateway profile when
present and any registered profiles. After preparation begins, it checks
saved supervisor root identities and Gateway sources. These checks leave
the operation and services alone. They cannot establish connectivity.
Recovery checks those identities again before replaying a prepared
operation and before clearing it. A failed check keeps the operation.

Follow `stop_and_report` even with exit 3. A blocked preflight exits 1.
`installation_root_changed` and `native_context_changed` report a saved
root mismatch for the supervisor and Gateway respectively.
`installation_root_unverified` means verification failed without proving a
mismatch. Keep the original records. If `gateway` says `additional_failure`,
another check also failed. For `gateway_source_unverified`, follow
`inspect_same_profile` with `delegate gateway status --json` on the same
root and profile.

When the supervisor refuses to repeat a recorded start, the pending
operation can retain the last refusal, such as `predecessor_boot_changed`.
`upgrade --status` reports that recorded reason with `stop_and_report`
and exit 3. It does not start a process or recover missing diagnostics
from older operations. If the command reports `refusal_save_unconfirmed: true`,
Delegate saw the refusal but could not confirm saving it. Keep that output
and stop even if a later status suggests retrying.

If a temporary download cannot be removed, check directory permissions
and whether the archive or its directories changed. Cleanup stops if it
detects a replacement. When another error also occurred, `cleanup` reports
`download_cleanup_failed` separately from the primary reason and action.
If cleanup alone failed after activation, the command exits 1 with
`state: ready` and `reason_code: download_cleanup_failed`. The selected
release is active. Do not repeat the update for a cleanup error.

If the staged directory disappears before preparation, supplying the same
verified archive can restore the offer. If that package is unavailable, use
`delegate upgrade --discard-offer OP` with the exact ID from status to
withdraw an unstarted offer. Exit 0 with `withdrawn` means the offer was
cleared without canceling work. This command cannot undo preparation or
activation. It does not change the saved default for the next update.

#### Manual and legacy supervisor handoff

Use this path only for a separate legacy supervisor operation. Do not combine
manual preparation with a managed update. Inspect a blocked preparation with
`delegate supervisor status --json`. To withdraw an interrupted manual
preparation before installation has been granted, use

```sh
delegate supervisor ensure-owner --abandon-upgrade OP --json
```

Use the exact operation ID on the original root. This releases only an eligible
drain. It cannot cancel a grant at `awaiting_installation`, undo migration or
override an installation decision. `upgrade_abandoned` with `abandoned: true`
means that preparation was released. Inspect current readiness separately.
A pending cleanup may request `repeat_abandon_upgrade` with the same ID.
An [unexpected entry](troubleshooting.md#other-files-in-the-state-root) does not stop
that cleanup. Status can name one in `first_blocker` and still request the repeat.
Do not delete records, reset state or start another migration.

Use the same state root throughout. Stop its scheduler and Gateway connector
before upgrading; preserve their definitions, profile and credentials. Quiesce
external/custom producers too, including any other configuration or state root
that targets this private Pueue endpoint and commands already in flight. The
private admission fence does not exclude arbitrary Pueue writers.

For a planned update, run this from a persistent user context outside a Delegate
task **before** replacing the installation. On macOS, run the preparation and
completion from the GUI login session and verify Keychain-dependent providers
afterwards; see [macOS login session](#macos-login-session):

```sh
delegate supervisor ensure-owner --prepare-upgrade --json
```

Check `delegate help supervisor ensure-owner` first. Older releases without
`--prepare-upgrade` use the reactive procedure from the new CLI after updating.
Check pinned connector service paths before preparation; keep an unsupported
source-installed profile stopped until its supported reinstall is available.

Keep the returned `supervisor_control.upgrade.operation_id`. Exit `3` means
draining or another pending prerequisite; follow the exact blocker and resume
the same preparation. `upgrade_prepared` with phase `awaiting_installation`
means preparation finished. Run your normal installer, then execute the returned
`completion_command` argv, using the new installation. For example:

```sh
delegate supervisor ensure-owner --complete-upgrade OP --refresh-owner --json
```

Replace `OP` with the exact returned identity. A proactive operation needs this
explicit completion even when the installer leaves the same paths/version in
place. Completion creates a fresh daemon generation. An unrelated ordinary
`ensure-owner` cannot authorize it. Repeating an already completed OP returns
its retained completion without another daemon launch or repair. Repeating it
while completion is recorded but the drain is not yet cleared finishes that
drain through the current resident; when the installed runner already matches,
its `--refresh-owner` no longer releases the resident that started the new
daemon, so restart custody stays direct. Completion
history stays immutable; a historical replay alone is not evidence that the
current generation is ready. Gateway's explicit upgrade separately requests
current readiness from Native. Ordinary `ensure-owner` retains its existing
startup and inspection-routing preparation.

Exact completion can advance that operation's own retained drain when Native's
queue and canonical maintenance proofs permit it. Active work stays pending;
it never authorizes another operation. Replaying completed A while B is current
returns A's history without refreshing B's serving owner. Cancellation,
transport and cleanup faults remain faults even alongside pending progress.
When a client error accompanies a validated owner outcome, the response retains
the owner's nonempty `reason_code`, or the local classification when it is empty,
and any validated upgrade report alongside the redacted client error.
The failed command still reports `stop_and_report`; retained progress does not
authorize another mutation or prove current readiness.

Local supervisor upgrade failures can also include
`supervisor_control.client_failures`. The installation upgrade command
reports the same local observations under `supervisor_client_failures`.
Human output labels each observation `supervisor client`, inline for an
installation update and on separate lines for supervisor commands.
Each entry records the local `phase`
(`prepare`, `handshake` or `mutation`), the executed `step`, a bounded `cause`
and `outcome_unknown`. Steps identify preparation, routing validation,
installation selection, launch-context capture/staging, records, local client
identity, dial, peer authentication, endpoint validation, request write,
reply read, reply validation or cleanup. Causes are `deadline`, `canceled`, `identity`,
`protocol`, `transport` or `operational`, derived from retained error types.
Filesystem errors such as a missing executable stay operational; a network
operation failure is transport. They do not expose raw errors or identify a
resident's execution stage.
Independent cleanup failures remain separate entries.

`outcome_unknown: true` means a mutation transport write was attempted without
a fully verified reply. It does not prove execution or failure at the owner;
preserve the same operation and do not replay the request. A validated owner
reply remains authoritative even if independent client cleanup fails. These
details supplement the existing reason, exit and next action; they never grant
a retry or owner replacement.

For a retained operation, `supervisor status --json` also includes a dated
`supervisor_control.upgrade.diagnostic`. This reads the exact root and operation
under the existing bootstrap lock. Its `migration` field distinguishes `absent`,
`target_prepared`, `successor_start_accepted` and `completion_recorded`. The
derived `target_prepared` stage includes every predecessor-shutdown substep
before successor Start acceptance; it is not the private journal's narrower
prepared phase. `target:
"validated"` means the canonical migration records match that operation; it is
not a live process observation. `selected_pair` distinguishes `unselected`,
`recorded_present` and `recorded_missing` using the recorded executable paths'
metadata, without executing or hashing them.

`predecessor_start` and `successor_start` distinguish `none`, `accepted` and
`birth_recorded`. These describe retained receipts, not current process liveness
or Wait closure; `none` is not proof that no process ever started. An accepted
Start without a recorded birth never authorizes another launch. A diagnostic
that cannot validate its facts reports `unknown` with a bounded `fault`; status
retains the operation and reports an error with `stop_and_report`. Its
`observed_at` dates this read separately from earlier maintenance failures.
Recorded completion remains history, not current readiness or an explanation
of a prior timeout. The diagnostic does not change the retained operation or
authorize recovery.

When a pending migration record is validated, `predecessor_shutdown` reports
the recorded `requested`, `dispatched`, `acknowledged` and `stopped` Boolean
values. All four keys are present even when false. Acknowledgement means clean
shutdown-command completion, not closure; stopped records historical closure,
not current process or Wait state. These are non-monotone receipt snapshots,
not a linear state machine. Already-unavailable predecessors can close without
shutdown dispatch. Missing, invalid, faulted and completion-history-only reads
omit the object rather than inventing false values. No combination grants
another shutdown, launch or helper refresh.

`fault: "lease_unavailable"` means the diagnostic's existing bootstrap lease
could not complete. Concurrent maintenance can cause this, but the code alone
does not identify contention or prove unreadable records. Preserve the error
and retained operation; an observation timeout does not establish task closure.

For a narrower current predecessor observation, supported builds provide:

```sh
delegate supervisor status --upgrade-predecessor OP --json
```

Use the exact retained OP and the same root. This option is restricted to
`supervisor status` and cannot combine with `--runtime-restart`. It requires a
current `migrating` operation with validated `target_prepared` records, a present
recorded pair, no predecessor or successor Start receipts, and all four
shutdown receipts explicitly false. Other states are refused without fallback.
It uses existing metadata and bootstrap exclusion, opens the recorded
predecessor through Core's alias-aware constructor, reads its queue and assesses
canonical maintenance evidence. A validated predecessor alias preserves the
original config when target preparation rewrites the primary callback. The read
can run bounded client `--version` and status commands; it never starts a daemon,
repairs config, recovers or shuts down anything.

Read `supervisor_control.upgrade.predecessor_observation` separately from
readiness. Its dated `stage` is `precondition`, `predecessor_probe`,
`queue_snapshot`, `maintenance_assessment` or `completed`; `state` is
`observed`, `blocked` or `failed`. Optional `cause` distinguishes
`deadline_exceeded`, `cancelled`, `predecessor_unavailable`,
`operational_fault`, `subject_changed` and `binding_verification_failed`. The probe itself combines endpoint
and queue checks; the stage alone does not identify a finer internal edge.

An optional `transport_source` reports the constructor branch for this current
read: `recorded_primary` or `validated_predecessor_alias`. It does not establish
config equality, a live endpoint or Wait custody. A ready endpoint is followed
by a fresh queue snapshot, including canonical binding validation. The observer
uses Core's constructor rather than the generic maintenance probe's primary
config comparison; an expected callback rewrite alone does not reject the alias
route or authorize primary restoration.

A clean unavailable endpoint can include `probe_reason: "endpoint_absent"` or
`"endpoint_refused"`, from that same observation. Neither establishes process
absence or closure. `binding_verification_failed` directly names a pure binding
refusal after a completed constructor and successful final attribution/cleanup.
Only that probe-stage fault retains its known `transport_source`; it does not
identify which config coordinate changed. Its human summary says predecessor
binding verification failed. The general outer `reason_code` is optional and
can be absent for this binding-only failure; read the nested cause. Clean
`probe_reason` stays absent on every error.
Other operational faults and failed root/OP/subject attribution, cancellation,
deadline or cleanup omit source and clean reason. Read both with the outer cause
and `stop_and_report`; no value grants a Start, selection change, record repair
or completion retry.

`completed` is published only after exact-subject revalidation and client,
lease and store cleanup. A safely attributed `maintenance_assessment` can
report a canonical blocker, including failed or unknown evidence. Subject drift or cleanup faults
invalidate that assessment. The existing full-control deadline bounds this
composite read (85 seconds by default); each client command retains its own
observation cap (5 seconds by default), and an earlier caller deadline wins.
Cleanup remains owned through closure. Even `completed` / `observed` proves
only this current prefix. It does not cover terminal-evidence preparation,
normal Store filesystem-support probes, target reopening, recovery-binding
writes, process capture, Wait custody, historical failure cause or provider
readiness. The command keeps `stop_and_report`; it never authorizes completion
or another mutation.

A successfully acknowledged predecessor shutdown is retained separately from
process closure. Reconciliation observes that same predecessor without sending
shutdown again just because its endpoint still responds. Successor launch still
requires Native's canonical closure proof. Older strict readers refuse populated
acknowledgement records, including completed migration history; use a compatible
build and preserve the operation and records.

If the installation was already replaced, ordinary
`delegate supervisor ensure-owner --json` detects a different selected pair,
creates or resumes one reactive operation, and fences new private admissions.
It leaves admitted tasks running until maintenance is safe, then hands serving
to the installed pair. Keep its operation identity across pending responses.
An ordinary current-pair call without a pending operation does not restart a
healthy daemon. Same-path replacement cannot be detected from path metadata;
use proactive preparation for that case.

Finish the current handoff before replacing the installation again. If a
candidate executable disappears before migration accepts its target, the same
authorized operation can select the current compatible installation. After
target acceptance, that target stays fixed. An unavailable accepted target is
a fault: preserve the operation and records, and report it without clearing
the fence or choosing another target.

A retained operation in `draining` can recover a stopped predecessor once,
using its exact saved installed pair. The drain owns the durable Start
acceptance and process-birth receipt. Recovery requires authenticated resident
ownership, bootstrap exclusion, settled current and historical daemon Wait
custody, verified stopped identity, and unchanged restore sources. Offline queue
checks can refuse recovery; they never prove readiness. Advancement still
requires the actual live queue and canonical maintenance proof.

An accepted Start is never replayed. Unknown birth, a changed or unknown boot,
a closed Wait, or an absent/mismatched recorded child reports `stop_and_report`
even with exit `3`. A later healthy endpoint cannot clear that reason. Only the
live invocation that proves Start never occurred can roll its acceptance back;
there is no automatic reset or provider retry. Older strict readers refuse a
drain containing the new `predecessor_start` receipt. Keep those binaries off
that root, and preserve the operation when recovery is exhausted.

`--refresh-owner` alone replaces only the serving helper when needed; it does
not authorize a prepared installation or claim daemon execution readiness.
Upgrade-driven refresh and missing-helper replacement through ordinary ensure
or manual migration refuse with `owner_refresh_successor_start_accepted`
and `stop_and_report` when a successor Start was accepted without validated
canonical completion, including an unknown birth. The current resident may own
successor's only Wait. Keep its operation and installation; do not retire it or
repeat refresh. Exact completion without refresh can proceed only when the
selected runner matches that resident. Otherwise restore the appropriate
installation before following the retained operation's recovery guidance.
Read `state`, `next_action`, `upgrade` and errors together: exit `0` can mean
prepared, helper refreshed, or historical completion. Only a response that
actually reports `owner_ready` confirms current admission preparation. Exit `3`
is pending, `1` is a fault/refusal and `2` is invalid input. Do not repeat an
uncertain mutation or replay a task that was created or may have been sent.
Inspect the saved operation first after a lost acknowledgement. Resume only
that operation through its reported maintenance guidance; an already recorded
completion authorization is never replaced by a new OP. Do not repeatedly
request helper refresh while following acknowledged pending progress.

After verified completion, restart the scheduler and connector from the new
installation. A Gateway profile pinned to a removed candidate executable needs
an explicitly supported service reinstall; do not edit its credential or profile
to hide that mismatch. Installation handoff does not rewrite task history,
schedule definitions, provider configuration or native sessions.

### Commands that need the supervisor at the same time

One command at a time starts the private supervisor of a state root. Another
command that needs it at that moment waits within its own time limit: 85 seconds
by default, `--control-timeout` for connector commands. It then uses the
supervisor that the first command started. If the first command fails before it
recorded a start, a waiting command starts the supervisor itself. Waiting
creates no task.

A command whose time limit ends first reports
`reason_code: "supervisor_start_in_progress"` and exits `1`. The same answer is
given when the start that it waited for ended without a supervisor:

| Command | Where | `next_action` |
| --- | --- | --- |
| `dispatch`, `continue` with `task_record: "not_created"` | `failure`, code `supervisor_setup_failed` | `retry_later` |
| `dispatch` with a task ID that you chose (`task_record: "unknown"`) | `failure`, code `supervisor_setup_failed` | `stop_and_report` |
| `supervisor ensure-owner`, `supervisor migrate` | `supervisor_control` | `retry_later` |

It started nothing and no other fault was found, so with `retry_later` run the
same command again. There is no `retry_after_seconds`, because the command has
already waited. A task ID that you chose for `dispatch` may already exist, so
check that task before you send it again. When another fault occurred as well,
the command reports that fault and `stop_and_report` instead.

A scheduled task waits in the same way. When its time ends and no task exists,
the occurrence saves only the code `supervisor_setup_failed` and
`next_action: "wait_next_occurrence"`, without the reason.

Two cases do not wait. `supervisor restart` replaces one exact owner, so it
answers at once with exit `3` and `retry_later`. And when a command was killed
after it recorded its start but before its supervisor took over, no other
command can start one until the time limit of that record ends; until then
commands can still fail with `supervisor_setup_failed` and `stop_and_report`.

### macOS login session

On macOS, provider tasks run in the security session in which their runtime's
Pueue daemon was started. Keychain-backed providers such as `claude:print` can
authenticate only when that session can read the login Keychain, which a plain
SSH session cannot. Claude Code can use file credentials instead
([Claude Code authentication](https://code.claude.com/docs/en/authentication#credential-management)).
A success through a provider that uses file credentials, such as Codex with
its `~/.codex/auth.json` login, does not test Keychain access.

When a command must start a new runtime owner and its caller runs outside the
user's GUI login session, for example over SSH, Delegate starts that owner in
the GUI session instead. This covers `supervisor ensure-owner` (including
upgrade preparation and completion), `supervisor restart`, `supervisor migrate`,
`scheduler serve` and the first `dispatch`/`continue` when no runtime is
running. Delegate submits a one-shot launchd job to the `gui/<uid>` domain that
runs the same establishment as the caller would; the caller then continues
with the owner it started. The request, including the caller's environment,
is kept under `<root>/gui-session/` (owner-only permissions) only until the
job reads it, and finished requests are removed. A Gateway connector admission
already uses the connector service's GUI session, and a nested invocation from
another root's task uses that root's owner.

The relay needs a GUI login for the same user on that Mac. When `gui/<uid>`
is unavailable, launchd refuses the job and Delegate withdraws it before it
starts, or the job stops before establishment (for example, it finds itself
outside the GUI session), the command starts the runtime in its own session
and prints a diagnostic on stderr; the `runtime_session` field then reports
`non_gui`. Once launchd accepts the job, Delegate never starts a second owner
itself. If the job's establishment fails, the command fails with
`next_action: "stop_and_report"` (in `failure` with code
`supervisor_setup_failed` for `dispatch` and `continue`, in `supervisor_control`
for `supervisor` commands), carrying the job's own supervisor `reason_code`
when it classified the failure, such as `state_unreadable`. A job that only
waited for another command's start is the exception: the command reports it as
[its own wait](#commands-that-need-the-supervisor-at-the-same-time). If the job
returns no result before the command's deadline, for example because it never
started, or its failure is unclassified, the `reason_code` is
`"gui_session_establishment_unresolved"`. In every case state is preserved:
after `stop_and_report`, inspect `delegate supervisor status --json` with the
same root arguments before any new attempt. Rerunning the same command joins the
same owner election. If
the job repeatedly fails to start, run the command from a Terminal in the GUI
login session instead, where no relay is used.

`supervisor status`, `supervisor ensure-owner` and `supervisor migrate` report
the running daemon's recorded session in an optional top-level
`runtime_session` object (macOS only; omitted elsewhere; it never changes the
exit code):

| `status` | Meaning |
| --- | --- |
| `gui` | The daemon was started in the user's GUI login session. |
| `non_gui` | The daemon was started outside it. `warnings` contains `code: "runtime_session_not_gui"`, `reason_code: "runtime_started_outside_gui_session"`. |
| `unknown` | The session is unverified: the daemon was started by an earlier release, or its record does not match the running daemon. |
| `absent` | No daemon is running. |

Each provider task also records the session it ran in. When `collect` reports a
validated Claude `provider_authentication_failed` diagnostic for a task that
ran outside the GUI session, `failure.next_action` is
`restart_runtime_in_gui_session` with `failure.reason_code:
"runtime_session_not_gui"` instead of `run_native_provider_login`: logging in
again does not change the running runtime's session. The session is context,
not a proven cause of that failure. Tasks without a recorded session, or that
ran in the GUI session, keep `run_native_provider_login`. Delegate does not
copy credentials or change Keychain access.

Attaching to a tmux session does not change the session that tmux was started
in. After an upgrade or other runtime start, verify actual task results
through each Keychain-dependent provider you rely on, for example
`claude:print`.

A running runtime does not change its session. `ensure-owner --refresh-owner`
alone replaces only the serving owner and `stop-owner` only releases serving;
the existing daemon keeps its session. To move the runtime for an authorized
context change, follow
[Execution context and logical migration](#execution-context-and-logical-migration)
and [runtime restart](../skills/agent-integration/references/runtime-restart.md),
preserving the original token and following
`next_action`. A daemon whose Wait was left with an earlier released resident,
for example after `stop-owner`, an owner refresh or an upgrade handoff, still
reports custody `available`; the restart waits for that earlier resident to
exit after the old daemon closes and reports `historical_owner_pending` (exit
`3`, repeat the same token) while it remains live. Custody `unavailable`, with
`reason_code: "runtime_restart_custody_unavailable"`, blocks this restart path,
for example when no daemon is running or none of this root's residents can
account for it; inspect the daemon's state and follow the existing recovery or
retained handoff guidance from the GUI session.

### Root context repair

`delegate gateway repair-context` explicitly reconciles a saved connector root
token after a device-number change. It requires the same original root, canonical
path and inode, validated startup history on its first repair and every canonical
task/inspection request. Later repairs use the immutable binding origin. It does
not relocate or adopt a copied/replaced root. Do not edit the profile, credentials
or task history to make a token match.

Use this order from a persistent user context outside Delegate-owned tasks:

1. Select or install the reviewed compatible build. Run
   `delegate supervisor ensure-owner --refresh-owner --json` to replace an old
   serving helper when needed, then finish the retained handoff with the same
   OP. Reactive mode uses `ensure-owner --json`; proactive mode requires its
   saved `--complete-upgrade OP` command. Require completed handoff and no pending
   generation transition before repair. Keep the compatible daemon running and
   ready for confirmation; its healthy current helper may remain running.
2. Stop the Gateway connector, scheduler and other writers/frontends through
   their supported controls. Preserve their original running/paused state.
3. Prepare and inspect the exact returned challenge, coordinates, digests and
   request counts:

   ```sh
   delegate gateway repair-context --json
   ```

4. After explicitly confirming the intended original root, no other live copy,
   and stopped incompatible writers/frontends, use that challenge:

   ```sh
   delegate gateway repair-context --confirm CHALLENGE --offline-cutover-confirmed --json
   delegate gateway doctor --json
   ```

5. After doctor verifies the root match, restart the saved connector service
   with `delegate gateway service start --json` if it was running, and restore
   only the producers stopped for this repair.

Add the same `--profile ABS` to Gateway commands for an explicitly selected
profile. Omit `--root` for the default store; for a recorded custom/historical
store add only its exact existing `--root ABS` throughout. Prepare is passive
and prints no saved token, wire guard or secret. A matching legacy context returns
`root_context_not_required` without enabling the feature. Confirmation revalidates
under the profile lock, inactive connector identity, bootstrap exclusion, live canonical root-wide
quiescence and nonblocking maintenance exclusion. It atomically adds
`root-context-binding-v1` and `context_binding` to `root.json`; registration,
profile, credentials, task requests and outcomes retain their bytes.

Clean native work blocks confirmation with `root_context_native_work_pending`,
exit `3` and `wait_for_native_work`. Observation, evidence and cleanup faults
report `root_context_evidence_unreadable`, exit `1` and `stop_and_report`.
Maintenance-lock contention also waits with exit `3`. A changed snapshot or
challenge reports `root_context_challenge_stale`; run passive prepare again
before confirming the new challenge. An identity mismatch remains
`native_context_changed` and requires `stop_and_report`.
A pure cancellation or deadline retains `gateway_operation_interrupted`, including
one that ends a quiescence scan after it saw only clean native work or ends the
command before a supervisor probe starts. A cancellation or deadline that ends
the command while a supervisor probe is already running also reports
`gateway_operation_interrupted`, but only after that probe settles with a
successful, valid result; a probe that settles with a failure or unusable
output still reports the evidence failure. Only the command's own ended context
counts: an internal bound that expires while the command continues is an
observation fault, including when the bound and the caller's context end at
the same moment. An
interrupted confirmation may already have committed; do not infer rollback or
repeat confirmation automatically. Run passive `gateway repair-context` on the
same profile, or `gateway doctor`, before another action. For an interrupted
confirmation, passive prepare with `already_reconciled: true` means the binding
is already committed: run `gateway doctor` instead of confirming again. A joined
concrete fault still reports the evidence failure.

This is a one-way compatibility cutover: older strict readers refuse the new
root feature on their next open; already-open old writers require operator
closure. The original token preimage remains immutable, and each later
acquisition must match the accepted canonical path/device/inode exactly. Another
device-number change requires another explicit repair.
[Automatic macOS restart checks](connector-contract.md#macos-restart-checks)
do not replace an explicit binding. See the
[connector contract](connector-contract.md#root-context-repair) for the binding.

### Execution context and logical migration

For an authorized change of a quiescent daemon's execution context, use
[runtime restart](../skills/agent-integration/references/command-reference.md#supervisor-runtime-restart):
inspect `supervisor status --runtime-restart`, retain its original startup token,
then explicitly request `supervisor restart --from-startup TOKEN`. This does not
perform provider login. `stop-owner` releases serving only; a new caller does
not relocate a daemon that is still running.

The default supervisor is private to the state root. Normal dispatch adopts a
reachable compatible generation and recovers the saved generation when its
endpoint is absent and its recorded installed pair remains available.
When an upgrade removes the old installed Pueue pair but its private daemon is
still alive, admission selects a compatible current installed transport and the
resident refreshes scheduling/capability evidence for that transport. This does
not restart the daemon or rewrite its launch witness or historical task records.
The saved executable paths remain provenance, not a request to execute deleted
files. Repeated admission reuses the refreshed evidence. If the serving owner's
installed helper was also removed, ordinary admission and `ensure-owner` use the
existing serving-release/replacement lifecycle from an outside invocation. The
old owner retains its daemon Wait custody; this does not cancel active work.
An unfinished accepted upgrade target also fences this missing-helper
replacement, including manual migration: keep its current custodian and follow
`owner_refresh_successor_start_accepted` / `stop_and_report`. Busy, uncertain or
concurrent handoffs can refuse safely. Inspect that same root before another
explicit attempt; do not replay a created or uncertain task.
A nested invocation cannot replace this owner: perform recovery from a prepared
persistent user context outside task-owned scope.

Passive `supervisor status` can report `state: "unavailable"`,
`reason_code: "scheduling_refresh_required"` and
`next_action: "run_supervisor_ensure_owner"`. Run the current installation from
a prepared persistent user context outside a task-owned scope:

```sh
delegate supervisor ensure-owner --json
```

Keep the same execution root (and its explicit `--root` if one was selected).
Do not edit saved executable paths or downgrade the scheduler database to repair
this condition. If the endpoint is stopped or cannot be verified, follow the
reported migration/refusal guidance instead. A replacement transport cannot
start a daemon while publishing the old daemon's launch witness.

An interrupted historical restart keeps its recorded target. If that target
cannot be verified or is not ready, recovery and explicit migration refuse
while preserving the record. This ambiguous legacy state has no automatic
repair.

Outside the retained installation-drain recovery above, an unmarked historical
generation must already be reachable before a fresh migration can inspect its
queue. Delegate cannot safely start it solely for inspection, so a stopped
historical generation has no automatic migration.
The refusal reports `reason_code: "historical_target_not_ready"` and
`next_action: "stop_and_report"`; dispatch keeps `supervisor_upgrade_required`
without a recovery command. Restoring readiness through the original
installation allows migration to inspect its queue. A migration that already
recorded a safe predecessor shutdown can still resume its installed successor.

Historical state-rooted executable copies are not used as the recovery client.
Recovery selects an installed client for those bindings and still validates the
recorded configuration and endpoint; an unavailable compatible installation
fails explicitly. See the [installed-executable rule](../agents/_data/product-boundary.md#installed-executables).

The explicit commands are for inspecting or repairing a real logical/configuration
migration:

```sh
delegate supervisor status --json
delegate supervisor migrate --json
```

`supervisor_migration_blocked` means migration was refused. Follow its exact
reason and next action. `wait_for_legacy_work` asks you to let existing work
finish; a refusal with another action is not an instruction to keep waiting.

Read `active_work` and `migration_readiness` separately. An ended queue row can
still lack native closure, so `active_work: "none"` does not make migration safe.
`first_blocker` identifies the bounded reason and exact task when known. When an
entry of the state root stops the scan, `kind` is `root`, `entry` is its path inside
the root, such as `tasks/unexpected`, and its `next_action` is `check_root`; see
[other files in the state root](troubleshooting.md#other-files-in-the-state-root). Status
keeps its own `next_action` when that step can still work beside the entry, such as
`repeat_abandon_upgrade` or `inspect_installation_upgrade`. Otherwise follow
the `next_action` of the blocker; `human_review_task` requires inspecting that task rather than
waiting for more queue activity or launching replacement work. Unknown queue
state or unreadable evidence cannot establish a clear maintenance assessment.
Pure contention on a work owner reports `owner_busy` with
`wait_for_legacy_work`; let that owner finish before retrying maintenance.
A maintenance scan stopped by its own deadline reports `first_blocker` with
`kind: "observation"`, `reason_code: "observation_deadline_exceeded"`, no task
ID and blocker `next_action: "retry_later"`. It names no faulty resource and
does not establish the cause. Command-level `next_action` is `retry_later` for
ordinary status and `run_supervisor_ensure_owner` while an installation upgrade
drains. A verified ensure-owner maintenance deadline before upgrade completion
advises `repeat_supervisor_ensure_owner` for the same OP; after completion it
remains a fault with `stop_and_report`. Mutating maintenance owners can record
memos for eligible closed tasks; passive reads record none. Memos can shorten
later scans but do not guarantee completion. Allow three ensure-owner attempts
in total for that OP, including the first timed-out one; passive status
neither counts nor resets this limit. After the third timeout, stop and report
the root, OP and returned guidance. For ordinary status, stop after three
deadline responses to the same request. Cancellation reports
`observation_canceled` with `stop_and_report`. A real evidence fault still wins
over a deadline. Migrate, restart and dispatch replies relayed by the resident
supervisor keep their existing guidance.
After a resident failure, `diagnostic_snapshot_at` identifies a later local
observation; it does not replace the original error or prove its cause.

`installation_binding` compares the selected runtime client and daemon with
recorded provenance (`scope: "runtime_selected"`,
`verification: "filesystem_metadata"`). Per-role availability is separate from
path relation. Missing files do not prove a process exited, and a matching path
does not prove which executable image a running daemon loaded. A compatible
live endpoint can still advise `run_supervisor_ensure_owner` for an installation
handoff.

`supervisor status` is read-only. It reports whether the state root has an
older inspection binding, whether that exact legacy endpoint is reachable, and
whether any queued or running work prevents migration. It does not start or
stop a supervisor. A completed migration reports `state: "migrated"` with
`migration_phase: "complete"`; compatible live adoption reports `state: "ready"`
with `migration_phase: "adopted"`. Both report `next_action: "none"` only when
current admission readiness is also verified. Explicit migration completes
ordinary scheduling preparation before reporting readiness. If that preparation
fails after migration has committed, the response retains `state: "migrated"`
and `migration_phase: "complete"` alongside an error and `stop_and_report`.
A completed `migration_phase` remains historical evidence even when current
readiness requires repair. Completed journal entries remain historical evidence.
If an installation handoff has finished but inspection routing still points to
its predecessor, status reports `legacy_present` and
`next_action: "run_supervisor_migrate"`. Gateway's current-readiness step and
ordinary `ensure-owner` complete the supported current-generation routing.
Historical completion replay does not repair it. Follow the returned guidance;
an interrupted or older flow can still require
`delegate supervisor migrate --json` with the same root.
Continuation and some provider
inspections can require this step. Admission may also finish an already prepared
edge; status still advises explicit completion until the edge is recorded as
complete. Follow a more specific maintenance blocker first.
An inspection journal still bound to an external Pueue
configuration reports `state: "external"` and
`next_action: "run_supervisor_migrate"`. The repair changes Delegate's
inspection routing; it does not operate on that external supervisor.

`supervisor migrate` runs Delegate-owned repair under the state-root
bootstrap lock. For a private daemon migration, it reopens the recorded legacy
binding, inspects its exact
queue, refuses to stop it while queued or running work exists, and
otherwise shuts it down through its own client and watches for the endpoint to
become unavailable after graceful shutdown. If it was the same private endpoint
used by the current bundled supervisor, Delegate starts that bundled daemon and
waits for readiness before recording the completed migration. Inspection routing
completes through its own journal; normal admission uses the recorded successor.
A completed private record alone does not prove that its inspection edge is ready.
The installation-upgrade owner completes its current generation's edge without
starting another daemon during that derived step. Gateway's separate readiness
intent can first use Native's ordinary startup owner if the exact published
installation has stopped. Explicit migration can also prepare that edge after
checking the current queue and
root-wide closure evidence. If the exact published current daemon has stopped,
this path can restart it normally before those checks; it does not repeat the
completed private handoff. A crash between these steps is resumed from the
immutable migration journals. A successful JSON response has
`supervisor_control.state: "migrated"` and
`supervisor_control.next_action: "retry_dispatch"`. The command never
migrates or stops an external Pueue configuration.

If the selected resident helper is missing, run `supervisor migrate` from
outside a Delegate task; it replaces that serving resident through the current
installation before migrating the supervisor.

When the inspection journal points to an external supervisor, the same command
prepares or reuses Delegate's private supervisor and records the
inspection handoff. Existing tasks and inspections keep their saved supervisor
bindings and can finish there. Both daemons and queues remain independent.
The completed journal marker selects the new inspection head; a retry resumes
that recorded private generation rather than choosing an unconnected directory.
Default private dispatch and model discovery perform this same safe journal
handoff automatically under the existing bootstrap lock. Private daemon or
configuration migrations still require the explicit recovery command.

For admission's narrow migration exception and retry precedence, use
[task creation](../skills/agent-integration/references/result-handling.md#task-creation).
General administration does not override an attempt's `stop_and_report`.

### Human maintenance permission

An ended private queue row without native lifetime closure can remain a blocker
on the same boot. Inspect its exact `first_blocker.task_id`; a cancellation
acknowledgement or elapsed time does not establish closure. For a cooperative
task whose recorded worker and every launch are positively absent, an operator
can grant permission for supervisor maintenance:

```sh
delegate settle TASK --prepare --json
delegate settle TASK --confirm CHALLENGE --json
```

Prepare reads existing evidence without repairing it. Review the exact task,
returned challenge and held claims before confirming. An agent must obtain the
human's approval for that task and effect; a challenge is a freshness check,
not proof of human identity. Confirm revalidates the ended row, root, receipts,
same boot, process incarnations and free execution owners before a create-once
write. Missing rows, live owners, unknown identities and conflicting evidence
refuse. Repeating the same confirmed challenge returns the immutable winner.

This records `allow_supervisor_maintenance` only. Native execution remains
unknown; it creates no accepted result, success, termination or continuation
permission. Scheduler, resource, session, workspace, custody and deletion claims
remain held. Status presents the administrative decision separately; collect
stops with exit `1`. Wait stops with exit `1` when `--all` includes a settled
member, or every member of `--any` is settled. `--any` keeps watching other
pending members until genuine readiness or the deadline. Settlement itself never
sets result readiness. A genuine later
outcome takes precedence. Connected completed migration history lets the same
permission remain usable for later maintenance without reconfirming it.
For a scheduled task, an unresolved occurrence can still prevent further runs;
maintenance permission does not free that reservation.

Inspection operations have a separate namespace:

```sh
delegate settle OP --kind inspection --prepare --json
delegate settle OP --kind inspection --confirm CHALLENGE --json
```

A complete legacy inspection can qualify for maintenance from its validated
request, receipt, start, completed result and independent worker observation,
even when its old queue row and executables are gone. Historical numeric IDs
are matched only against their own receipts. Expired unstarted GuardianWait
inspections use canonical recovery. These cases need no human permission.
Valid tracked exact scopes, partial launches and positively previous-boot
lifetimes also use normal recovery. Explicit settlement preparation directs
these cases to `supervisor ensure-owner` rather than offering a challenge.

Manual inspection settlement retains native safeguards: a valid unresolved
cooperative lifetime, an existing free owner, same-boot recorded processes
positively absent, and an exact ended or positively absent queue label under the
canonical generation mapping. Live processes, active/ambiguous labels, malformed
evidence and unknowable legacy execution refuse. Preparation writes nothing;
confirmation creates only maintenance permission. The response identifies the
inspection operation and acknowledged missing scope-closure fact. This does not
make the operation eligible for deletion or admission proof. Canonical closure
supersedes optional permission, including after previous-boot recovery.

If inspection settlement reports `invalid_evidence_record` for `submission.json`,
the saved claim failed validation. For example, it may identify a different
request or have an invalid timestamp. Follow `stop_and_report`. Preserve the
journal and report the inspection ID, record name and reason code without
sharing the record contents. A failed durability check leaves the verdict
unconfirmed.

Admission-only submitted tasks report `admission_only_unlaunched` with
`cancel_task` guidance. Explicit cancellation uses the existing durable launch
refusal; settlement does not cancel a task. Missing control facts are reported
separately in `control_fact`, naming a record, target kind, executable or queue
observation without publishing its unrestricted native cause.
An inspection ID passed to task `status` gets observational inspection guidance;
only an explicit settlement request points to `settle --kind inspection`.

Return to the blocked maintenance command after confirmation. Settlement does
not execute that command. An unproven task on an external supervisor can still
block root-wide maintenance: this private permission does not authorize changes
to its external queue. Previous-boot evidence uses existing explicit recovery;
rebooting is not a promise of closure. Preserve evidence on refusal.

## Supervisor binding

The saved configuration and endpoint identify a private supervisor generation.
Later controls validate that binding and the live supervisor's required queue
behavior. An installation upgrade alone does not invalidate a compatible
generation already serving its endpoint or authorize replacing it.

The configuration parser accepts YAML and JSON-form YAML with strict fields
and bounded depth, aliases, nodes, and document size. Before first publication,
bootstrap may choose a compact socket name inside the same private supervisor
directory to fit the host limit. A published binding stays authoritative;
changing its configuration or endpoint uses the explicit migration flow.
An extremely deep root can still exceed the socket limit; see
[troubleshooting](troubleshooting.md#supervisor-configuration-fails).

`delegate-run` normally resolves beside `delegate`. The absolute global
`--runner` option selects a custom integration, even when it names that
bundled worker. Task compatibility and correction decisions are owned by the
[runner option guidance](../skills/agent-integration/references/command-reference.md#dispatch).
`status` and `collect` do not use the override.

A compatible live generation is adopted under its saved binding. If its
endpoint is unavailable, Delegate recovers that same recorded generation when
its ownership and availability are proven. Another compatible installation
may observe a live endpoint; that alone does not authorize starting a different
generation. An unresolved transition, ownership conflict, or unavailable
generation retains the explicit migration requirement.

Recovery preserves task history and recorded generation provenance.
Delegate reconciles a proven metadata mismatch within the same generation;
it does not relabel a running supervisor. Legacy bindings still require a
usable supervisor and valid configuration/endpoint checks.
`collect` may recover the private supervisor only to observe an already
requested budget stop; it never submits provider work.

See [supervisor recovery](#supervisor-recovery) and
[troubleshooting](troubleshooting.md) for operator actions.

## Scheduler reliability and multi-task wait

See the canonical [wait](../skills/agent-integration/references/command-reference.md#wait)
and [schedule reliability](../skills/agent-integration/references/command-reference.md#schedule-reliability)
contracts for finite any/all observation, immutable failure hooks and mutable
opt-in quota policy. Host readiness does not certify schedule success.

Stop the scheduler before explicit `delegate scheduler migrate --json` when
`migration_required` is reported. Passive reads never perform that
migration. It preserves old definitions, occurrences and task evidence.

Dispatch, schedule creation and continuation support
`--output-silence-timeout DURATION`; default off, explicit `0` disables, and
continuation inherits otherwise. Waiting for background work counts as silence;
an open question [pauses the limit](../skills/agent-integration/references/continuation.md#output-silence-policy).
The normal wall budget remains in force.
