# Troubleshooting

Use the saved JSON response and exit status. For task creation, observation,
retry, rejection, or recovery decisions, follow
[result handling](../skills/agent-integration/references/result-handling.md).
Use [bounded failure diagnosis](../skills/agent-integration/references/result-handling.md#failure-diagnosis)
to inspect available evidence and relevant local read-only metadata without
another generic troubleshooting request. Environment changes, retries and
destination replacement still need authorization covering that action.

| Symptom | Guidance |
| --- | --- |
| CLI missing, unusable, or outside harness PATH | [Installation](installation.md); apply the reported PATH change and start a new session. |
| Provider not found or runtime check fails | Compare the exact process PATH and profile's declared capabilities. An inspection-worker failure alone does not prove provider misconfiguration or missing login. [Discovery](../skills/agent-integration/references/command-reference.md#providers-and-capabilities). |
| Authentication blocked | Use the provider's native setup guidance in [providers](providers.md). Preserve the blocked attempt; keep credentials out of task state. |
| Mode, model, effort, or review target unsupported | Check the [provider table](providers.md) and [request options](../skills/agent-integration/references/command-reference.md#dispatch). |
| Model discovery failed | Read both status and exit; `native_command_failed` means the provider model command started and returned an unsuccessful process result. Its child exit and cause are unavailable; do not infer an authentication failure. Use the [model contract](../skills/agent-integration/references/command-reference.md#choosing-models-and-effort). |
| No task was created or creation is uncertain | Follow [task creation](../skills/agent-integration/references/result-handling.md#task-creation); a returned ID alone is insufficient. |
| Resource-pressure refusal | Follow the bounded choice in [task creation](../skills/agent-integration/references/result-handling.md#task-creation). |
| Task still pending, or lifetime finalization pending | Follow [observation](../skills/agent-integration/references/result-handling.md#observe-and-collect) on the same task. |
| Remote connection, trust, admission or transfer failure | Preserve `remote:ID`, the `remote` object when present, connectivity and concrete errors. Interpret [remote response fields](api.md#remote-responses), then follow [remote observation and uncertainty](remote-delegation.md#observe-reconnect-and-collect) and [SSH support limits](remote-delegation.md#ssh-support); connection loss does not authorize redispatch. |
| Schedule has no runs | Follow the [scheduler walkthrough](getting-started.md#recurring-tasks) to check the saved definition, installed command surface and independently started foreground scheduler. Saving a schedule does not start it; readiness does not prove an occurrence ran. |
| Schedule history looks stale, a reservation remains active, or a released run has no answer | Inspect the same task using [scheduled result handling](../skills/agent-integration/references/result-handling.md#scheduled-execution-results). |
| Schedule query reports database busy, missing storage or schema/evidence errors | Keep the root and IDs. See [history/read behavior](../skills/agent-integration/references/command-reference.md#schedule-history-and-execution) and [storage rules](architecture.md#scheduler-storage); do not delete state or create another task as repair. |
| Timed out, interrupted, cancelled, or continuation busy | [Continuation](../skills/agent-integration/references/continuation.md) owns precedence and exact-session recovery. |
| Workspace or checkpoint pending/busy | [Workspace results](../skills/agent-integration/references/result-handling.md#managed-workspace-results) and [checkpoint results](../skills/agent-integration/references/result-handling.md#checkpoint-results). |
| Rejected answer | Follow [result handling](../skills/agent-integration/references/result-handling.md#observe-and-collect); use [offline recheck](../skills/agent-integration/references/result-handling.md#offline-recovery) only when offered. |
| Valid outcome accompanied by an operational error | Keep the outcome and report the ancillary error; follow [result handling](../skills/agent-integration/references/result-handling.md#observe-and-collect). |

## Wrong state root, ID or path

A command that cannot use a path or ID that you passed names it and says what to
change. Common causes:

| Message or reason | What to do |
| --- | --- |
| `state_root_not_initialized` | Check `--root`. A dispatch initializes a new root. To read earlier work, pass the root that holds it. |
| `state_root_unsafe` | Run `chmod 700` on the directory, or `chmod 600` on the file that the message names, after you check its owner. |
| `state_root_invalid` | Check `--root`, or restore the named file from a backup. Keep the directory; do not write a new `root.json`. |
| `state_root_access_denied` | Check `--root`, and the owner and mode of the directory or file that the message names. For the directory, also check each folder above it. |
| `brief_unavailable`, `cwd_unavailable` | Check the path given with `--brief` or `--cwd`, and the permissions of each folder in it. You must be able to enter the directory of `--cwd`; listing it is not needed. `continue` uses the directory of the earlier task. |
| `state_entry_unexpected` | Look at the entry that the message names, such as `tasks/unexpected`. If Delegate did not make it, move it out of the state root. Otherwise keep it and report it. See [other files in the state root](#other-files-in-the-state-root). |
| `state_entry_unsafe` | Check the owner of the folder that the message names, then run `chmod 700` on it. |
| `state_entry_unreadable` | Check access to the folder or entry that the message names, and its disk. Then run the command again. |
| `task_creation_unfinished` | Nothing has started for this task. Ask again in a moment. If it stays, the creation was interrupted: check that the command that creates it no longer runs, then start the work again as a new task. |
| `task_not_found`, `remote_task_not_found` | Check the task ID and the root. The task can belong to another root. |
| `task_guardian_lost` | The Delegate process that watched the task is gone. Check the task's directory and running processes yourself. After the next restart of the computer, run the command again. |
| `state_placement_rejected` | Choose a state root outside the working directory and every directory that the provider can write. |
| `provider_executable_not_found` | Install the provider's CLI, or add its directory to the `PATH` of the command. |
| `gateway_not_connected` | Run `delegate gateway connect` for this profile, or check the profile that you named. |

`delegate doctor` reports the same reasons for a root without changing it. The full
list is in [Wrong state root or ID](../skills/agent-integration/references/refusals.md#wrong-state-root-or-id).

### Other files in the state root

macOS Finder writes a `.DS_Store` file into each folder that you open, and other
programs leave similar files. They do not stop Delegate. You do not need to remove
them, and Delegate does not read, change or remove them. One exception:
[`tasks prune --apply`](cli-reference.md#task-history-retention) removes the whole folder
of a task that it retires, with every file in it.

What Delegate ignores depends on the folder:

- In `tasks`, `inspections`, `workspace-operations` and `workspaces`, work is always a
  folder. Delegate ignores every ordinary file there whose name is not an ID. Anything else,
  such as an unknown folder or a link, could hide work, so Delegate stops and names it.
- In `task-refusals`, in `gateway-origins` and in the `stop` folder of a task, the files are
  the records. Delegate ignores only ordinary files with a name like `.DS_Store`. Another
  name, such as `notes.txt`, could be a damaged record, so Delegate stops and names it.

`supervisor status` and `doctor` check the first four folders before an upgrade does, and
name the entry. Status also gives its path in `first_blocker.entry`. If the `next_action`
of status is not `stop_and_report`, you can take that step before you correct the entry.

## Interrupted installation update

Start with `delegate upgrade --status --json` for a managed update. Keep
the operation ID. A package manager or `version` can show a newer package
while activation is pending. Follow a specific `next_action` before the
general phase guidance. Exit 3 alone does not authorize retry.

| Observation | Next action |
| --- | --- |
| `refusal_save_unconfirmed: true` | Keep the original refusal, operation ID and output. The saved status may be missing this refusal. Do not retry on the strength of a later status. |
| `predecessor_boot_changed` or another supervisor start refusal with `stop_and_report` | Keep the operation ID and reason. A start accepted before reboot cannot be repeated safely. Do not restart, reinstall or retry the upgrade to clear it. |
| `installation_root_changed` | Stop and report the supervisor root mismatch. Preserve the original root and operation records. |
| `installation_root_unverified` | Stop and report the failed root check. Preserve the records. The check could not establish whether the root changed. |
| `native_context_changed` | Stop and report the [Gateway identity mismatch](#gateway-root-context-no-longer-matches). Keep the original root, profile and operation ID. |
| `gateway_source_unverified` | Inspect `delegate gateway status --json` for the original root and profile. The check could not verify the saved source. |
| `offered` | Use `delegate upgrade --ask` to choose. For manual control, finish or cancel remaining work and use `delegate upgrade --continue`. |
| `preparing` | New work is fenced. Check running tasks and producer status. Preserve completed results. |
| `restoring` | Delegate is preparing to restart services on the previous release. If you see `gateway_pause_unconfirmed`, [check the original connector](#gateway-pause-during-rollback). |
| `returning` | Delegate is restoring service on the previous release. Canceled tasks stay canceled. |
| `granted` or `resuming` | Keep the selected release and records. Resume the same decision, without reinstalling or downgrading. |
| `offer_release_missing` | Supply the same verified package or explicitly withdraw that unstarted offer with `delegate upgrade --discard-offer OP`. |
| `release_role_invalid` | Check the named file inside the release directory. It must be a regular executable owned by your account without group or other write permissions. Leave the launch links on PATH intact. |
| `release_reply_invalid` | The named command returned a malformed version response or more than 1,024 bytes. Check that the installed files came from the same trusted release. |
| `release_version_mismatch` | The Delegate version differs from the package label, or the private Pueue client and daemon disagree. Verify the package and its source before continuing. |
| `release_probe_exit` | The named version command exited unsuccessfully. Check that it can run with its dependencies. |
| `release_probe_timeout` | The native supervisor confirmed expiry of the version check. Inspect startup delays and system load. |
| `release_probe_unconfirmed` | The supervisor could not confirm a clean result. Check the installed `delegate-run` and system execution restrictions. A direct version command alone cannot establish supervised execution. |
| `download_cleanup_failed` | Check temporary directory permissions and possible file or directory replacement. Leave unrecognized files alone. A `ready` result still means activation completed. If `cleanup` appears alongside another error, follow the primary action as well. |
| `login_cleanup_pending` | The service decision is recorded. Check permissions for the temporary job. A later login can clean up its own obsolete definition without repeating activation. |
| `root_preflight_failed` | Check the original root, access and `delegate supervisor status`. If a supervisor upgrade is pending and another check also failed, keep the records and investigate both before continuing. Do not create a replacement root. |
| `service_preflight_failed` | Check `delegate scheduler status --json` and the same profile's `delegate gateway upgrade --preview --json`. |
| `login_recovery_unavailable` | Check the graphical login and permission to create the temporary job. On Linux with a manual host, use one active X11 or Wayland session for this user. Retry the same update when the session and user manager are available. |
| `inspect_installation_upgrade` | Use the installation status above. A single supervisor cannot release this change. |

Keep the first message, `reason_code` and any `detail_code`. Later status
can be idle if the check ran before an operation was saved. A restored
service does not restore canceled tasks. Follow `check_installation` before
trying again. For `stop_and_report`, keep the records and report every
failure shown. Never delete a lock or a saved operation to clear an error.

| Where the update stopped | What to check |
| --- | --- |
| Previous installation | `release_layout_partial` names missing commands. Check the original directory for `delegate`, `delegate-run`, `pueue` and `pueued`. For a role detail such as `release_role_missing`, check the named executable, owner, type, execute bit and write access. A link or identity mismatch needs inspection of the original installation and active links. |
| Package selection | For an invalid Homebrew descriptor, keg or npm handoff, check the version and launcher selected by the original installer. A package, policy or root mismatch requires the original operation and its settings. A downgrade refusal requires a newer release. |
| Release download | For a request, redirect or HTTP error, check access to the published release. For invalid metadata, a missing platform or a manifest error, check the stable tag and matching asset and checksum. For staging or transfer errors check temporary storage and the connection. For `upgrade_canceled` or `upgrade_deadline_exceeded`, inspect status to see how far the update progressed. |
| Release archive | For a missing or unreadable archive, check the package name, platform and file access. For `release_archive_checksum_mismatch`, verify the source and matching digest. For invalid gzip, tar, entries, trailing data or an incomplete archive, obtain an intact matching distribution. Never bypass verification. |
| Local storage | Check available disk space, permissions and ownership for the reported stage. An unsafe record failed its privacy checks. An invalid record failed validation. Preserve both and check the original installation. If a lock, write, switch or cleanup is unconfirmed, inspect status before taking further action. A Gateway profile registration can also fail on this installation lock. Keep the profile intact. |
| Saved operation | `upgrade_plan_invalid` means the plan could not be decoded or validated. Check which version created it. Invalid version labels, reason codes or stop-request IDs can block recovery. For `installation_destination_invalid` check that the installer and destination match. For `upgrade_participants_mismatch` preserve the original task roots. For `upgrade_target_mismatch` preserve the original installation and release directory. Keep all records for diagnosis. |
| Offer | `upgrade_not_pending` and `upgrade_offer_absent` mean there is nothing to continue or discard respectively. For `upgrade_offer_mismatch`, compare the exact ID with status. For `upgrade_discard_unavailable`, preparation has started. Follow the saved operation. |
| Task or supervisor preparation | If the prompt, inventory, cancellation or drain cannot be confirmed, inspect current tasks and supervisor status for the same root. A stop request alone does not prove closure. For `outcome_unknown: true` keep the operation ID and inspect status. Do not resend the supervisor request. |
| Scheduler, Gateway or login recovery | Check the named service and original profile. A pause or resume marked `unconfirmed` needs a status check, even if another service recovered. For login registration or cleanup check the login session, job target and permissions. Keep the original job and operation ID. |
| Automatic package update | A launch error means the updater could not start. For an unsuccessful exit, inspect its output. For `package_submission_unconfirmed`, inspect upgrade status and do not submit another job. |
| Skill refresh | A pending item can follow successful activation. Check the receipt, target, bundle or hook named by its action. Keep local changes and review permissions. For `integration_refresh_interrupted`, inspect installed skills separately. |

An armed recovery job targets the same pending operation at graphical login
(macOS LaunchAgent or Linux systemd user graphical session). Previously
manual hosts recovered there stop on logout. If one service resumes but
another fails, the operation can remain pending across logins. Check each
service separately. On Linux, each recovery attempt binds all manual hosts
it launches to the same login. Switching sessions
doesn't transfer them, even if the user manager keeps running after logout.
A managed Gateway keeps its own service settings. A disabled or unavailable
login manager, a removed target or conflicting evidence can prevent recovery.
For a pending managed operation, follow the returned action from the same
installation. A separate supervisor operation with no managed upgrade uses
[manual recovery](cli-reference.md#manual-and-legacy-supervisor-handoff).
Do not remove a database or drain record to clear a migration error.

### Gateway pause during rollback

One connector that is still closing can delay service restarts across
the installation, even if a scheduler error triggered the rollback.
Keep the first failure report. Check `delegate upgrade --status --json`
and `delegate gateway status --json` with the original root and profile.
If the pause remains unconfirmed, preserve the operation and follow its
`next_action`. Do not start a second connector or replace the profile.
Once service resumes, [check the same device through the Gateway](gateway-connect.md#native-root-and-profile).

## Gateway upgrade and scope errors

This section describes Native 0.11.0 / Gateway 0.4.0. Check installed help
before using these commands. Native owns execution choices
and defaults; connection/workspace commands no longer accept provider/model/
effort/permission/budget policy flags. Do not reconstruct an old ceiling as a
client-side execution rule. New Native budgets are explicit positive durations
or `unlimited`. Unlimited requires Native capability `execution-budget-v1`.

A saved old-policy profile or unavailable saved executable uses the supported
same-profile upgrade flow:

```sh
delegate gateway upgrade --preview --json
delegate gateway upgrade --accept-execution-policy-removal --json
```

Preview reports source/count observations; it does not run Native/service checks.
Acceptance needs authorization to remove obsolete execution policy. It stops the
owned connector and uses existing SDK profile, Native supervisor and OS service
owners, with a compare against the saved source before selecting the installed
binary. Registration, credentials/generation, original root, disabled approvals,
revisions, pins and history stay preserved. Follow `upgrade.phase`, `failure`,
`next_action` and pending supervisor evidence. Do not edit journals/source paths,
create replacement state, copy an executable, use tmux or repeat login to bypass
a blocked prerequisite. A stopped connector is not provider-task closure.

On macOS, same-user SSH can manage the existing `gui/UID` service domain; the
calling shell need not run in Aqua. `gateway_gui_session_required` with
`check_user_gui_session` means that domain is unavailable. Check that the intended
user has a graphical login; do not create another registration or tmux session.
Registration still does not prove provider authentication or execution readiness.
Accepted upgrade maintenance also uses that GUI domain automatically, preserving
the existing validated service PATH across pending retries. It copies no other
SSH environment or credentials. `gateway_upgrade_uncertain` requires inspection
of the same profile; do not launch replacement maintenance. In contrast,
`gateway_upgrade_not_started` confirms a pre-claim refusal and recorded exact-job
cleanup; follow its next action to run the same command explicitly again.
`gateway_upgrade_review_required` carries Native's `stop_and_report`; preserve
the exact operation and inspect its Native blocker instead of retrying. A known
initial installation-verification failure permits correcting the installation
and retrying, while ambiguous historical receipts remain uncertain. An invalid
private record reports `gateway_upgrade_record_invalid` with `stop_and_report`.
An accepted GUI result carrying a non-null passive observation section is also
invalid: accepted maintenance and passive modes are separate contracts. Such
data is rejected before presentation; do not edit the record to force a retry.

`gateway_source_conflict` means Native refused an upgrade-intent comparison.
When present, top-level `source_conflict.stage` and `source_conflict.cause` name
the actual failed comparison. SDK connection conflicts use the different
`gateway_connection_conflict` code. Before choosing a remedy, inspect the same
profile passively:

```sh
delegate gateway upgrade --preview --observe-invocation --json
```

`upgrade.invocation_observation` exposes the validated retained target and dated
scope/source/target equalities. `absent`, `not_applicable` and `unobserved` are
distinct; a failed read supplies no retained facts. A different target alone
does not identify the earlier refused branch or establish retry eligibility.
The view does not read child cleanup/progress or authorize a binary switch,
record reset or accepted replay. See the [observation contract](gateway-connect.md#native-root-and-profile).

`gateway_upgrade_uncertain` does not identify a missing result or dead GUI job.
A retained public phase that existing reconciliation cannot continue, unresolved
staging, missing outcome or ownership evidence, and an ended observation context
can reach that code. Stop that attempt and read the same profile with
`delegate gateway upgrade --preview --observe-progress --json` when supported.
This adds validated recorded result/proof/marker facts without a launchd probe,
cleanup or new invocation. Use them to narrow the cause; an independently completed
Native operation does not itself reconcile the GUI record. Preserve exact
operation references and leave recovery to the existing owner.

For the narrowly supported failed `supervisor_transition` record, or an already
no-new-operation constrained invocation, the explicit
`gateway upgrade --accept-execution-policy-removal --resume-retained-current`
uses the owner-selected retained executable and fresh readiness checks. It never
repeats Native Ensure or selects another operation. Read the
[recovery contract](gateway-connect.md#constrained-retained-current-recovery)
before using it; a progress read alone is not eligibility or permission.
`gateway_upgrade_resume_absent` means no active record;
`gateway_upgrade_resume_incomplete` means required valid evidence is missing;
`gateway_upgrade_resume_not_eligible` means an unsupported record class. Each
exits 1 with `inspect_same_profile`, without authorizing another accepted retry.
Corruption and independent faults keep their original classifications. Do not
reset records, switch defaults or infer connectivity from a successful start.

`gateway_upgrade_resume_unsupported` means the feature is macOS-only; no retained
state was evaluated. `gateway_upgrade_target_unavailable` means lookup or metadata
validation failed, including missing, inaccessible or nonexecutable files.
`gateway_upgrade_target_changed` means canonical resolution changed. Neither target
error means journal corruption or permits choosing another target. Preserve
`inspect_same_profile` and inspect the original selected installation.

`gateway_native_readiness_required` means a successful Native inspection found a
pending transition or handoff that an existing no-new-operation restriction
cannot perform. Inspect the same profile/root; it is not a source-path mismatch
or permission to run Ensure. An older retained child may still return the legacy
`gateway_source_conflict` without a detail. Keep that actual response; neither a
new parent nor an absent detail identifies its erased cause.

For successful status/doctor with `identity_in_use=true`, unknown credential state
and omitted identity fields are a supported unobserved shape. A zero expiry is
not an observed certificate failure. Check the independent root result and use
owner-client capabilities for connectivity; do not repeat an accepted upgrade
because a local credential observation was withheld.

Approve an existing ancestor once. New project selection and browsing use a
scope ID and relative path; manual project/temp aliases are not needed. Whole
Linux `/tmp` and macOS resolved user temp plus shared `/tmp`/`/private/tmp` are
automatic. Preserve `scope_discovery_error` instead of substituting a guessed
path. Missing paths, changed versions, special-file reads and escaping symlinks
are explicit failures, not evidence that content was filtered. Git structural
`candidate`/`partial` is not repository validation.

Scoped models requires all three selection guards and an exact opaque path
workspace token in a bounded regular file, not JSON or a regenerated token.
A supplied cwd must match the derived canonical path. Historical project-token
SHA guards are for saved tasks, not fresh admission. See the
[connector contract](connector-contract.md#scoped-model-discovery).

The paired Gateway candidate exposes `prepare_continuation` over guarded Native
`continue`, using the exact predecessor and a separately correlated successor.
Preserve uncertain delivery and observe the same operation; do not fall back to
another dispatch. Installed-provider and Cloud acceptance are specific to the
tested installation/client, not implied by CLI capability discovery.

If a cloud login expires, follow the Gateway
[cloud login guide](https://github.com/hishamkaram/delegation-layer-gateway/blob/main/docs/cloud-login.md).
The IdP must issue refresh grants and the real client must use them. Increasing
device certificate or WSS timeouts cannot establish a seven-day cloud session.
No tenant change or seven-day soak is proven by local tests. After refresh,
resolve the original operation; authentication renewal does not authorize a retry.

## Supervisor configuration fails

Use [supervisor recovery](cli-reference.md#supervisor-recovery) for explicit
Delegate administration. Preserve the root and recorded bindings. Report
conflicts, unreadable state, or unknown endpoint ownership without editing
records, deleting state, running process searches, or operating Pueue directly.

If status reports `active_work: "none"` but migration is blocked, inspect
`migration_readiness` and `first_blocker`. When `first_blocker` has an `entry`, that
entry of the state root is the blocker; see
[other files in the state root](#other-files-in-the-state-root). Queue completion
alone does not prove native execution closed. `human_review_task` identifies a task whose evidence
needs review; waiting for queue activity cannot supply missing closure proof.
Keep the exact task ID and reported reason. A later `diagnostic_snapshot_at`
describes the local diagnostic observation, separately from a resident error.

`observation_deadline_exceeded` means the maintenance scan exhausted its
observation budget. It identifies no faulty resource and does not establish
the cause. Follow command-level `next_action`. For `run_supervisor_ensure_owner`,
run ensure-owner for the retained operation; for
`repeat_supervisor_ensure_owner`, repeat the original ensure-owner request with
the same root, flags and OP. Follow other actions as reported. Mutating
maintenance owners can record memos for eligible closed tasks; passive status
records none. Memos can shorten later scans but do not guarantee completion.
Allow three ensure-owner attempts in total, including the first timed-out one;
passive status neither counts nor resets this limit. After the third timeout,
stop and report the root, OP and returned guidance. For ordinary status, stop
after three deadline responses to the same request. Do not cancel tasks, delete
records or start a new upgrade to work around it.

Scans grow with retained task history. To bound it, an operator can run the
supported [task history retention](cli-reference.md#task-history-retention)
command as separate, explicit maintenance: preview with
`delegate tasks prune --older-than AGE --json`, then add `--apply` deliberately.
It is not a recovery step for a deadline or a blocked upgrade, it refuses every
task it cannot prove closed and unreferenced, and it is one-way for the root.
Never remove task directories by hand. For `retention_busy`, wait for the
other cleanup to finish before retrying. For `runtime_transition_pending`,
finish the upgrade, migration or restart first. Keep any separate storage or
cleanup failure and follow its action.

For [automatic retention](cli-reference.md#automatic-retention), inspect
`delegate scheduler status --json`. Check the policy source, next due time and
last refusals. A temporary age lasts one session. To keep an age, explicitly
start the host with `--retention-older-than AGE --save-retention`. A saved
fault survives ordinary restarts. Follow the reported action and review
retirement evidence before re-enabling. A paused host has no scheduled retry.

After retention, a retired ID's `status` exits `1` with `history: "pruned"`, a
`retirement` synopsis and `control_fact.reason_code: task_pruned`; other task
commands and `wait` report `task_pruned` with `next_action: none`. The result and
logs are gone, and nothing can recover or rerun that task. `continue --task` of a
retired task returns `predecessor_pruned` with `correct_request`, also when
retention retired it while the continuation was in admission inspection: continue
a retained successor or dispatch a new task. A new dispatch with the retired ID
returns `task_pruned`; choose a new ID.

After a completed installation handoff, `legacy_present` with
`run_supervisor_migrate` means inspection routing still needs completion.
Gateway's supported upgrade requests current readiness from Native; ordinary
`ensure-owner` also retains its startup and routing preparation. Replaying a
historical completed upgrade does not repair current state. For an interrupted
or older flow, follow the same root's explicit migration guidance; existing
tasks retain their identities. Follow [supervisor recovery](cli-reference.md#supervisor-recovery)
for blocker priority and prepared-edge behavior.

For an eligible same-boot private ghost, see
[human maintenance permission](cli-reference.md#human-maintenance-permission).
It can unblock maintenance after explicit human confirmation; it cannot turn
unknown execution into proven closure or release task/resource/schedule claims.
An unproven external task remains a conservative maintenance blocker.

A prepared installation upgrade remains fenced until its exact OP is completed
explicitly. Use the saved `completion_command` from the new installation;
ordinary `ensure-owner` does not authorize proactive completion. For an update
already applied, reactive `ensure-owner` drains and resumes the same operation.
Follow [installation upgrades](cli-reference.md#installation-upgrades), including
quiescing writers outside Delegate's private admission path. Never clear the
bootstrap journal or edit saved executable paths to bypass a blocker.
Finish the handoff before another installation replacement. A missing candidate
can be reselected before target acceptance; an unavailable accepted target
remains a fault. Preserve that operation and report it. See the same upgrade
procedure for the exact boundary.

A readable active installation upgrade can prevent ordinary supervisor
migration. A pure upgrade fence reports `transition_pending`; an independent
state-read or cleanup fault remains a hard failure. Inspect the same operation's
dated `supervisor_control.upgrade.diagnostic` in `supervisor status --json`
before choosing another action. This distinguishes recorded migration and Start
progress without proving current readiness or clearing a previous
`stop_and_report`. Follow the retained installation-upgrade guidance rather
than repeating manual migration to diagnose it.

An upgrade's optional `supervisor_control.client_failures` separates local
preparation, handshake and mutation failures from the owner's reported result.
Read every entry, including cleanup. `outcome_unknown: true` means a mutation
write was attempted without a verified reply; it is not permission to resend.
Keep the exact operation, stop that attempt, and use dated observations to
diagnose it. A local deadline does not identify which resident step failed.

The diagnostic's `target_prepared` stage covers a validated target record before
successor Start acceptance, including predecessor shutdown and closure work.
Read `predecessor_shutdown` as recorded facts: acknowledgement is not closure,
and recorded closure is not current readiness. An absent object means that
this read did not publish validated shutdown facts, not that every flag is
false. Bootstrap `lease_unavailable` can reflect a concurrent maintenance
holder; it does not by itself mean damaged state.

`owner_refresh_successor_start_accepted` means Native cannot validate completion
of an accepted target Start. Refresh would detach progress from the resident that
may own its Wait, so Native keeps that owner serving and reports
`stop_and_report`. Do not repeat refresh, reset the journal or launch a second
target. Preserve the exact OP and use the matching resident installation for
completion; see [installation upgrades](cli-reference.md#installation-upgrades).

A clean absent or refused predecessor during a retained drain can make passive
`supervisor status` exit `0` with `active_work: "unknown"`,
`migration_readiness: "unknown"` and a `predecessor_unavailable` observation
blocker. This is a completed observation, not readiness or an empty queue.
`ensure-owner` pending remains exit `3`; real evidence/cleanup faults exit `1`.

A retained drain can perform one proven cold predecessor Start. If its reason
reports unknown birth, changed/unknown boot, a closed Wait, or an absent/mismatched
recorded child, follow `stop_and_report` even with exit `3`. A healthy endpoint
or later clear queue cannot authorize another Start. Preserve the OP and records;
there is no automatic reset or provider retry. Older binaries refuse a populated
`predecessor_start` receipt. See
[installation upgrades](cli-reference.md#installation-upgrades).

For an installation mismatch, compare both client and daemon observations in
`installation_binding`. File availability and path equality are metadata only.
Neither a missing old keg nor a reachable endpoint establishes which executable
image is running. Follow the explicit recovery action without editing bindings.

An extremely deep root can exceed the host's Unix socket path limit even with
Delegate's compact socket name. Cold owner routing checks this byte budget
before accepting a startup or launching its child, and the child checks it again.
The owner endpoint adds 14 bytes to the canonical root path; the pathname
validator permits 107 bytes on Linux and 103 on macOS. Choose a shorter root for
a new installation; do not move an existing task's state as a recovery shortcut.

On macOS, a login available in a GUI terminal or tmux does not prove an existing
supervisor started from SSH has the same access. Compare the exact execution
contexts within [bounded failure diagnosis](../skills/agent-integration/references/result-handling.md#failure-diagnosis),
without exposing credentials or inherited environments. A later command does
not relocate the running supervisor; changing its context needs covering
authorization.

When changing a quiescent daemon's execution context is authorized, use the
[explicit runtime-restart contract](../skills/agent-integration/references/command-reference.md#supervisor-runtime-restart)
from that intended context. Keep the original startup token across retries.
Passive custody and completed restart observations do not prove provider login;
preserve rejected tasks and verify any separately authorized new task normally.
If the old daemon is alive but unreachable, repeating restart cannot progress;
investigate that daemon's availability without clearing the saved fence. A
pending shutdown may persist until its underlying command fault is fixed.

For an installation handoff, a clean shutdown acknowledgement does not prove
daemon exit. The same operation waits for canonical closure without resending
an acknowledged shutdown while the endpoint still responds. Keep following its
reported pending or fault action. Do not delete the journal/history or switch to
an older build that cannot read the retained acknowledgement; see
[installation upgrades](cli-reference.md#installation-upgrades).

## Gateway root context no longer matches

A device number can change across a reboot, even when the root path stays
the same. On macOS a managed upgrade can preserve the original connector
token using [evidence recorded before restart](connector-contract.md#macos-restart-checks).
If an installation is still pending with `stop_and_report`,
preserve it and stop. Do not retry the update or confirm an offline repair.
Missing startup evidence (`root_context_history_unavailable`) also requires
`stop_and_report`.

For the same original root, canonical path and inode, follow
[root context repair](cli-reference.md#root-context-repair): select the compatible
build, refresh the serving helper, finish the same upgrade OP, stop producers,
prepare, then explicitly confirm the returned challenge and offline attestation.
The compatible daemon must remain running and ready for confirmation; its
healthy helper may remain running. Run Gateway doctor before starting
the saved service. Do not re-enroll, edit credentials, delete history or move the
root to bypass this mismatch. A copied, moved or replaced root is refused.
After explicit repair, a further device-number change requires explicit
repair again.

## Provider starts but the result is rejected

`provider_startup_failed` means a process exited with a positive status
before structured events. It does not identify authentication or configuration
as the cause. Preserve the task and reported diagnostics. A missing Codex
sign-in reports `provider_authentication_failed` instead, in ordinary and
interactive tasks: run `codex login` in the context the task uses, then start a
new task. For a custom Codex provider with its own token, renew that token
instead.

`interaction_record_failed` means that Delegate could not save or read its own record
of an interactive task, for example because another process held its lock for too
long, or because the conversation filled the record. It is not a failure of the
provider. Read what the provider wrote with
`delegate logs`, then continue the task or start a new one.

A provider may reject a model, deny a command under its native restrictions,
or change its output contract. Compare the reported evidence with the
[provider guide](providers.md). Keep global settings and credentials intact;
an adapter error is also possible. An upgrade preserves earlier task outcomes
and recorded contracts.

## Deferred maintenance warnings

`delegate: lifetime custody release deferred` reports deferred maintenance.
The task's authoritative outcome, publication, and exit status remain unchanged.
Observe the same task/root using
[result handling](../skills/agent-integration/references/result-handling.md#observe-and-collect).

`delegate: task maintenance observation deferred` reports a maintenance
observation fault. Preserve the warning and follow the same task-observation
guidance. Neither message authorizes manual state deletion, inferred recovery,
or a new provider launch.

## Scheduler installation and upgrade observations

After an upgrade, inspect `delegate scheduler status --json`. `host_ready` is
only lifecycle readiness; `ready` additionally requires available installation
health. Follow the reported action to inspect or restore the intended installed
Delegate/runner pair, then restart the foreground scheduler. Observation never
repairs files, restarts the host or replays missed occurrences. Per-schedule
outcomes remain in `schedule health` and history.

If `service_pause_failed` includes `retention_policy_write_unconfirmed`, the
scheduler could not confirm its final cleanup record. Preserve the records.
Check `delegate upgrade --status --json` for the original operation and
`delegate scheduler status --json` for the host and retention state.
A `restored` scheduler can run schedules while automatic cleanup stays
paused. Follow the [retention action](cli-reference.md#automatic-retention)
and report the storage failure. After resolving it and confirming the
upgrade is no longer pending, stop the host and start a fresh session
before upgrading again. An ordinary start uses the saved policy. Supply
a temporary age again only if you still want that override.

A pending metadata probe returns unknown health. If kernel filesystem I/O is
permanently blocked, stopping can remain pending indefinitely while the scheduler host keeps its
ownership lock. The observation timeout does not cancel kernel I/O. Do not delete state
or launch a competing host to bypass that ownership.

`delegate doctor --json` reports advisory scheduler compatibility separately
from top-level issues/exits. `newer_schema` requires a compatible newer build:
downgrading the executable does not reverse a database migration. Doctor never
migrates, repairs or creates scheduler storage. Preserve the existing state.

## Unattended Claude authentication

A validated structured `provider_authentication_failed` diagnostic asks for
native provider login; the task still has `provider_output_rejected`. Follow
`run_native_provider_login` in the intended native context. Delegate does not
perform login or automatically retry. Unknown output remains generic rather
than guessing authentication from arbitrary text.

On macOS, launchd/SSH processes can have different Keychain access from a GUI
terminal. Successful terminal login does not prove unattended access or which
account a provider fallback selected. Delegate starts new runtimes from SSH in
the user's GUI login session when one exists, but a runtime that was started
outside it keeps that session until it is replaced. `delegate supervisor status
--json` reports it as `runtime_session.status: "non_gui"`, and `collect` then
answers a Claude authentication failure with
`next_action: restart_runtime_in_gui_session` instead of
`run_native_provider_login`. Logging in again in a GUI terminal does not change
the running runtime's session. Follow
[macOS login session](cli-reference.md#macos-login-session) to move it to the
GUI session. Delegate does not copy/inject credentials,
change Keychain access, or offer a token-login workaround. Establish the native
provider login/access in the host's intended context; preserve task evidence if
it remains unavailable. Authentication diagnostics do not identify an account,
credential source or the cause of a particular Keychain denial.
