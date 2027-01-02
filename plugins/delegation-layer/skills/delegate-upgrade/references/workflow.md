# Delegate upgrade workflow

## Establish the subject

Inspect `command -v delegate`, `delegate --version`, and installed help before
using version-dependent options. Read supervisor and scheduler status in the
intended user/configuration context. Omit `--root` for ordinary work: the CLI
resolves its configured default. Preserve an explicitly supplied or already
recorded custom root exactly throughout. Never assemble or search other roots.

Retain the existing upgrade operation ID and read phase, reason, next action,
and errors together. Completed historical migration is not current readiness.
Capture producer identities and whether each service or schedule is currently
running or paused. Do not print credentials, environments or provider output.

An upgrade request covers necessary preparation and completion. Diagnosis alone
does not authorize installation, cancellation or settlement. Reuse existing
user authorization; ask only for an unresolved user decision or an actual
required confirmation. Human settlement confirmation must remain explicit.

## Planned installation replacement

Run the handoff from a persistent user context outside Delegate-owned task
lifetime. Never dispatch a task to upgrade its own supervisor. If invoked from
such a task, report the outside-context command for the user instead.

On macOS, that context must be the user's GUI login session, not a plain SSH
shell. The completion starts a runtime that keeps the session of its caller,
and providers that need the login Keychain, such as `claude:print` when Claude
Code stores its login there, can fail authentication in an SSH session.
With a saved Gateway profile and an existing GUI login, `delegate gateway
upgrade` can run over SSH; otherwise report the GUI-session commands and the
GUI-login prerequisite for the user. See
[macOS login session](https://github.com/hishamkaram/delegation-layer/blob/main/docs/cli-reference.md#macos-login-session).

Identify the installed package before preparation or installer changes. For Homebrew,
inspect `brew list --versions` and match the selected Delegate installation to
its installed formula. Use that exact formula for `brew upgrade`; the executable
name `delegate` does not establish a formula name. If native inventory cannot
establish the package, stop with the preserved OP instead of guessing.

### Managed installation

If installed help supports `delegate upgrade`, read `delegate upgrade --status --json`
before replacing files. Keep the same installation and operation. Follow
the reported action even for an offer. If it says `stop_and_report`, report
the reason and operation ID and stop, including on exit 3. Do not start a
manual supervisor handoff alongside a managed update.

Explain that the default cancels running and queued tasks on participating
roots. Preserve the user's saved policy or explicit override. For a one-time
choice use `--ask` in a terminal or `--tasks=wait` to let tasks finish.
Use `--set-default` only to save a requested policy. Without an answer, leave
the offer pending. For manual mode let the user finish or cancel work, then
use `delegate upgrade --continue` as authorized.

If an offered release disappears, supply the same verified package.
If unavailable, only an authorized withdrawal may use
`delegate upgrade --discard-offer OP` after verifying the exact ID and
`offered` phase. Report `withdrawn` as removal of the offer with no task
cancellation. Preserve refusals after preparation begins.

For a managed shell install use `delegate upgrade`. For global npm or Homebrew
use the verified original package manager. A compatible running host checks
for updates. Otherwise activation can occur on the next active command.
Use `delegate upgrade` to apply the installed package now. A version read
does not activate it. Quiesce authorized external writers separately.
Delegate coordinates compatible schedulers, registered connectors and task
admission. Keep previously paused schedules and stopped services inactive.

Report the returned state and any requested stops. An interrupted upgrade can
resume at graphical login. Before a grant the coordinator can restore previous
service. Canceled tasks stay canceled. After a grant retain the target.
Report pending plugin or skill work separately. Never overwrite local edits,
enable hooks or change trust as part of recovery. Follow **Verify and restore**
below after a managed update. Skip the manual steps unless independently
required for a legacy handoff.

### Legacy handoff

Quiesce authorized scheduler, connector and external producers through their
supported controls, including other-root aliases to the same private endpoint.
Drain fences participating admissions only. Preserve definitions, service
profiles and credentials.
Do not enable producers or schedules that were already stopped or paused.

Check `delegate help supervisor ensure-owner`. Where supported, run
`delegate supervisor ensure-owner --prepare-upgrade --json` before replacing
the installation. Keep the returned OP and completion command. Exit 3 means
pending: inspect the exact blocker and observe/resume that same operation.
Only `awaiting_installation` with preparation complete permits replacement.
Older builds without preparation support use their documented reactive path.

Update through the user's selected installation mechanism. Never silently
switch Homebrew to a shell/npm installation, retain an old keg as recovery,
change provider setup, or overwrite an unrelated installation. Verify the new
CLI selection, then execute the returned completion argv with that installation.
A proactive operation requires explicit completion, including same-path updates.

## Installation already replaced or operation interrupted

Inspect the existing OP before another mutation. If an installation operation
owns the root, follow `delegate upgrade --status --json` and its reported
action. For an interrupted manual preparation the user wants to withdraw,
check installed support and same-root supervisor status first. Only an eligible
drain before installation authorization can use
`delegate supervisor ensure-owner --abandon-upgrade OP --json`.
Keep the exact OP. Repeat only for clean `repeat_abandon_upgrade` guidance.
`upgrade_abandoned` releases that drain. Inspect readiness separately.
Do not withdraw an installation grant, clear an uncertain Start or abandon
a coordinated root. Keep any refusal and its next action.

For a separate reactive handoff, ordinary
`delegate supervisor ensure-owner --json` resumes it when the
selected installed pair changed. Do not create a replacement OP, reinstall
again, or repeatedly refresh the owner to escape a blocker.

Finish this handoff before another installation replacement. Before target
acceptance, the same operation may reselect a missing candidate using the current
compatible installed pair. After acceptance the target stays pinned. An unavailable
accepted target is a fault; retain the OP and report its exact guidance.
A lost acknowledgement is not permission to replay a task or mutation.

Ordinary logical migration and an installation handoff have different owners.
If same-root status contains `supervisor_control.upgrade`, keep that OP; manual
`supervisor migrate` is not its completion route. Read the operation's phase,
reason and next action together. Where supported, its dated `diagnostic`
distinguishes target preparation, accepted Start receipts and recorded
completion. `target_prepared` includes predecessor shutdown work. Optional
`predecessor_shutdown` flags are non-monotone journal receipts, not current
process liveness or Wait custody. Missing fields are unavailable evidence,
never implied false values. A diagnostic does not clear a prior stop or grant
another mutation.

If installed help advertises `supervisor status --upgrade-predecessor OP`, that
explicit read can inspect a narrower current predecessor prefix. Use it only
for the exact same-root `migrating` OP with validated `target_prepared` records,
recorded pair present, no predecessor/successor Start receipts, and all four
shutdown flags explicitly false. Do not infer false from omission or change
state to satisfy these conditions. Preserve `predecessor_observation` stage,
state, cause and any bounded maintenance blocker. `completed` / `observed`
means this prefix and its final validation/cleanup completed; it does not prove
target reopening, recovery writes, process capture, Wait custody, historical
cause or readiness. The read retains `stop_and_report` and grants no mutation
or replay. Other phases and receipts remain under their existing guidance.

The read uses Core's alias-aware predecessor constructor. Optional
`transport_source` is `recorded_primary` or `validated_predecessor_alias`; it
reports selection, not config equality, endpoint liveness or Wait custody.
Target callback preparation can legitimately change the primary while a
validated alias preserves the predecessor. Do not restore primary config from
that mismatch. Bounded client version/status commands are possible, never a
daemon Start. A ready endpoint is followed by canonical binding validation and
a queue snapshot.

An optional `probe_reason` distinguishes a clean `endpoint_absent` from
`endpoint_refused` in that same read. Neither proves process absence or closure.
Missing detail supplies no finer fact. `binding_verification_failed` directly
names a pure binding refusal after a completed constructor and successful final
attribution/cleanup. Its retained source names only that completed selection,
not which coordinate changed. Preserve an omitted outer `reason_code`; this
binding-only branch uses its nested cause rather than inventing a general
`observation_failed` value. Clean probe_reason remains absent on every error;
other operational/context errors or failed final continuity/cleanup invalidate
source and clean reason. The composite read uses Native's existing full-control
deadline, preserving earlier caller cancellation and each command's own cap.
Even a completed prefix
omits terminal preparation, normal Store filesystem-support probes and the
later completion effects. No value grants cold recovery, another selection,
record repair or a completion replay.

If ensure/completion reports `observation_failed` or local `client_failures`,
keep the failure and any validated owner progress separately. Client phase,
step and cause identify only a local edge; a failed reply after a mutation
write leaves its outcome unknown. Do not infer rollback, no effects or task
failure, and do not rerun to recover the reply. A bounded passive status read
on the same root and OP can show later progress without explaining the earlier
failure. Follow the actual blocker before another separately authorized action.

`observation_deadline_exceeded` on an upgrade OP means the maintenance scan
exhausted its observation budget; it identifies no faulty resource and does not
establish the cause. Follow command-level `next_action`. For
`run_supervisor_ensure_owner`, run ensure-owner for the retained operation; for
`repeat_supervisor_ensure_owner`, repeat the original ensure-owner request with
the same root, flags and OP. Mutating maintenance owners can record memos for
eligible closed tasks; passive status records none. Memos can shorten later
scans but do not guarantee completion. Allow three ensure-owner attempts in
total, including the first timed-out one; passive status neither counts nor
resets this limit. After the third timeout, stop and report the root, OP and
returned guidance. Follow different guidance immediately. Do not cancel tasks,
delete records, run `tasks prune` or start another upgrade.
`observation_canceled` remains `stop_and_report`.

A retained drain may recover its stopped predecessor once. It requires the
exact saved installed pair, verified stopped identity and unchanged restore
source, settled current/historical daemon Wait custody, and authenticated owner
and bootstrap exclusion. Offline queue checks only reject unsafe recovery;
advancement requires the actual live queue and canonical maintenance proof.

The retained drain owns Start acceptance and birth. Unknown birth, changed or
unknown boot, closed Wait, or absent/mismatched recorded child requires
`stop_and_report`, including with exit 3. A later healthy endpoint cannot clear
it. Only the live invocation proving Start never occurred may roll acceptance
back; there is no automatic reset or provider retry. Older strict readers refuse
a populated predecessor Start receipt. Keep them off that root and retain the
OP when recovery is exhausted.

## Follow the actual blocker

Use the installed build's typed reason and next action. An admission-only
ordinary task may require explicit `cancel`; do not cancel unrelated work or
infer task closure from a missing queue row or executable. Inspect the exact
ID and request before taking a user-authorized cancellation action.

A `first_blocker` with `next_action: check_root` names one entry of the state
root in `entry`, such as `tasks/unexpected`. It could hide work, and waiting does
not clear it. Show the entry and the message to the user. Do not move, change or
delete it without their approval. If the status itself still gives another step
than `stop_and_report`, such as `repeat_abandon_upgrade`, take that step now.
Otherwise repeat the same request with the same root and OP after the entry is
corrected.

Complete historical inspections may qualify from their validated journal
records. Expired unstarted inspections use their supported recovery owner.
Wait only for an actual owned operation or unexpired deadline. Distinguish
pending handoff from storage, identity, installation and cleanup faults.

For a supported unresolved inspection, use the installed settlement command
and explicit inspection kind. Prepare is observational. Present the challenge,
permission, retained claims and unresolved native facts to the human. Never
confirm a real challenge automatically. Settlement grants supervisor maintenance
only; it does not publish a result, prove native closure, or release resource,
session, workspace, custody or deletion claims. A positive live identity or
unprovable legacy execution cannot be waived by confirmation.

No moving/deleting records, direct process killing, manual Pueue repair,
executable copying/fingerprinting, invented roots or silent replay is a recovery
step. `delegate tasks prune` is separate maintenance that only the user chooses
explicitly. It is never an upgrade, deadline or blocker recovery step.
After proving eligibility, cleanup enables `task-retention-v1` before the
first retirement record. Even if interrupted with zero retirements, the root
can permanently require a version that supports the feature.
A managed handoff preserves the session's retention choice, including
a temporary override of a saved age. Automatic cleanup defers or skips during
an unfinished transition. Never change retention as an upgrade step. A concrete refusal
ends that attempt; bounded read-only diagnosis may continue. Preserve actionable
evidence rather than retrying uncertain work.

## Retained Gateway GUI recovery

For Gateway upgrade uncertainty, preserve the same root/profile and inspect
supported passive progress before choosing an action. Before using an authorized
`--resume-retained-current` request, read the
[constrained recovery contract](https://github.com/hishamkaram/delegation-layer/blob/main/docs/gateway-connect.md#constrained-retained-current-recovery).
This recovery is macOS-only. Only the owner can qualify the exact failed class or an already no-new constrained
request. This never repeats Ensure, changes default selection or attributes a
missing Native operation. A refusal ends that attempt; preserve its typed error
and next action rather than resetting records or retrying automatically.

## Explicit Gateway root context repair

For a saved SDK root token that no longer matches after a device-number change,
use the installed `gateway repair-context` command only for the same original
root, canonical path and inode. Do not re-enroll or edit the profile, credentials
or task history. On the local macOS APFS startup Data volume, a managed
upgrade can verify a changed device number after reboot using evidence
saved before recovery was armed. This does not change the procedure for
a remaining mismatch or an explicitly repaired root.

1. Select/install the reviewed compatible build. Run
   `delegate supervisor ensure-owner --refresh-owner --json` when an old helper
   needs replacement, then finish the same retained OP. Reactive mode uses
   ordinary ensure; proactive mode needs the saved `--complete-upgrade OP`
   command. Require completed handoff and no pending generation transition.
2. Stop the Gateway connector, scheduler and other writers/frontends through
   their supported controls. Keep the compatible daemon running and ready for
   confirmation; its healthy current helper may remain running.
3. Run `delegate gateway repair-context --json`. Prepare is passive and returns
   digests, origin/accepted coordinates, request counts and a concrete challenge,
   never the saved token, its wire guard or secrets. On the first repair it
   checks validated startup history; later repairs use the immutable binding
   origin. Every canonical task/inspection request is checked. A matching legacy
   context reports `root_context_not_required` with exit `1` and
   `run_gateway_doctor` without enabling the feature.
4. Obtain the human's explicit confirmation of that exact challenge and offline
   assertion: intended original root, no other live copy, incompatible
   writers/frontends stopped. Never auto-confirm. Then run
   `delegate gateway repair-context --confirm CHALLENGE --offline-cutover-confirmed --json`.
5. Run `delegate gateway doctor --json`; only after the root match is verified,
   restore the saved service with `delegate gateway service start --json` if it
   was running, and restore other producers to their original state.

Use the same optional `--profile ABS` throughout Gateway commands. Omit `--root`
for the CLI default; preserve the exact explicitly selected or recorded
custom/historical `--root ABS` otherwise. Never invent or search another root.
Confirmation revalidates under profile/identity, bootstrap, live root-wide
quiescence and nonblocking maintenance exclusions. It atomically adds `context_binding` and required
`root-context-binding-v1` to `root.json`; registration, profile, credentials,
canonical requests and outcomes retain their bytes. Older strict readers refuse
the new feature on their next open; already-open incompatible writers still
require operator closure. The original token preimage stays immutable; every
acquisition must match the accepted canonical path/device/inode exactly. Another
device-number change requires another explicit repair. Moved,
replaced or copied roots refuse; the no-other-live-copy fact remains the
operator's attestation. Local checks cannot prove closure of nonparticipating old writers or absence
of another copy. A refusal is not permission to reset state or retry work.

Read the typed failure and next action with the exit status. Exit `0` completes
only prepare/confirmation, not service or provider readiness:

| Failure | Exit | Required action |
| --- | --- | --- |
| `root_context_transition_pending` | `3` | `complete_existing_supervisor_transition`; finish the same OP. |
| `root_context_runtime_active` | `3` | `stop_gateway_service_and_producers`. |
| `root_context_native_work_pending`, including maintenance-lock contention | `3` | `wait_for_native_work`; do not bypass the owner. |
| `root_context_challenge_stale` | `1` | `prepare_root_context_reconciliation`; obtain human confirmation for that exact new challenge. |
| `root_context_history_unavailable` or `root_context_evidence_unreadable` | `1` | `stop_and_report`; evidence, observation and cleanup faults are not retryable busy. |
| `native_context_changed` | `1` | `stop_and_report`; never replace a profile or try another origin to hide a binding/token mismatch. |

Pure cancellation or deadline reports `gateway_operation_interrupted`, exit `1`,
`inspect_same_profile`, including one that ends a quiescence scan after it saw
only clean native work. An interrupted confirmation may already have committed;
do not infer rollback or confirm again automatically. Run passive
`gateway repair-context` on that same profile, or `gateway doctor`, first.
`already_reconciled: true` means the binding is committed: run doctor rather than
confirm again. A joined concrete fault remains an evidence failure. No response
authorizes a task/provider retry or state reset.

## Verify and restore

Resume the same handoff until the response proves current supervisor readiness;
exit zero alone can mean preparation, helper refresh or historical completion.
Restart only producers this workflow stopped, from the verified installation,
and restore their original state after supervisor readiness. Check service
selection and scheduler readiness before resuming an explicitly requested
schedule. Preserve previously paused schedules unless the user requests resume.

Report installation selection, supervisor completion/readiness, scheduler
readiness and any actual scheduled occurrence separately. An installed binary
or ready scheduler does not prove provider execution succeeded. Report exact
OP, commands/results, unresolved blockers and any producer still stopped.

On macOS, verify actual task results through each Keychain-dependent provider
the user relies on, such as `claude:print`; a success through a file-credential
provider does not test Keychain access. If authentication fails after an SSH completion, follow the
linked GUI-session guidance. Do not refresh the owner or stop serving to move
the runtime; neither changes the daemon's session.
