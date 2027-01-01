# Delegation Layer Invariants

This document establishes the normative operational invariants for the delegation layer. All agents, adapters, and tools must comply with these invariants across all executions.

## 1. Terminal Authority and Immutability
- **Sole Authority**: `outcome.json` is the sole terminal authority. `result.txt` or `publish.reject` alone is merely a payload file and does not establish task completion.
- **Sealed Evidence Required**: An outcome can only be published after raw output files (`raw/stdout`, `raw/stderr`, etc.) are closed, synced, and sealed by `provider.exit` containing a canonical manifest and SHA-256 digest.
- **Payload & Outcome EEXIST**:
  - On payload EEXIST: candidate bytes, length, and digest must match the existing file exactly; mismatch is an invariant fault.
  - On outcome EEXIST: candidate decision must match the existing outcome. A valid existing winner is never overwritten and is preserved.
- **Replay & Idempotence**: Collection is purely observational and recovers existing sealed evidence; it may reconcile the saved Pueue binding and enter lifetime recovery only for an already-requested stop. A queue-row end alone cannot publish terminal facts, and collection never launches, retries, or resumes paid provider work.

## 2. Task Identity and Turns
- **One Task = One Turn**: A task represents one initial user-request turn and
  at most one provider launch. Explicit native clarification replies and
  active-turn steering belong to that same task; they do not create another
  initial user message, reset its budget, or grant another launch. Guidance may
  make the provider add native turns to the same invocation. Provider-owned
  background-agent completion remains within the original invocation. A new
  user-request turn requires a separate continuation task.
- **Continuation by Reference**: Resuming or continuing a conversation creates a new task with a new unique task ID bound to an explicit layer-recorded session handle.
- **Session Handoff**: A continuation may transfer a session claim after a validated terminal outcome, a durable Pueue-ended observation for a budget or opt-in output-silence stop backed by a guardian lifetime-termination record with independently proven empty scope, or a closure-proven interruption: canonical closed lifetime evidence with a free runner lease for a turn whose publication is unknown, with no seal or outcome. A sealed turn is collected first, never handed off as interrupted. This evidence proves only that the predecessor turn ended for handoff; it never establishes task completion or replaces `outcome.json`.
- **No Shared Mutability**: Original task records, identities, and results remain immutable and sealed. Launch count and execution metadata are preserved per task.

## 3. Supervision, Deadlines, and Forbidden Signals
- **Execution Budget Authority**: The immutable task request owns an explicit
  finite or unlimited budget. Fresh admissions never apply a time default.
  Nanoseconds and lifetime/start/stop mode markers derive from that request.
  Unlimited removes execution expiry, not cancellation, native completion,
  at-most-once launch or the requirement to prove closure. Historical omitted
  schedules retain their legacy per-provider policy without rewriting records.
- **Explicit Lifetime Owners**: Pueue owns scheduling and worker-row state. The
  application lifetime state machine is the sole owner of native-lifetime
  transition policy; the live guardian and recovery paths enter that same
  policy while holding the task's lifetime-owner lease. Task or inspection
  storage owns its create-once intent, registration, worker, launch, and
  termination records. The execution runner owns pipes, capture, and provider
  process `Start`/`Wait`. The live guardian owns its native scope handle and
  lifetime-owner lease through finalization; the worker never destroys or
  releases the native scope.
- **Lifetime Commit Order**: Persist the deterministic scope intent before
  creating a native scope, registration before starting the managed worker,
  and the exact worker identity before acknowledging its hello. Persist each
  observed provider launch before acknowledging that launch. Persist
  independently proven empty-scope termination and one durable worker
  completion disposition before native-scope disposal or lifetime-owner
  release: the started worker's exact child-`Wait`, or `not-started` when
  `Start` failed and no process identity exists. When `Start` succeeded but the
  worker's identity was never persisted, its child-`Wait` carries no worker
  binding. That worker never received its hello acknowledgement and so could not
  launch a provider; a cooperative scope closes on such a `Wait` only with an
  empty durable launch set. A worker whose hello acknowledgement was never
  attempted holds no launch authority. When the worker's identity is known,
  the guardian requests an abort through that exact identity in
  `internal/lifetime`, retrying a failed abort while its child-`Wait` is pending.
  The worker's original start and sole `Wait` share one lifetime owner.
  Darwin uses an audit token. Linux checks the child with `waitid` and uses
  the original pidfd when available. Without a pidfd, the owner observes
  exit without reaping, then closes the PID signal path before handing the
  child to `Wait`. A concurrent abort must recheck identity under that same
  lock and finish delivery before handoff. A failed child check never
  authorizes a signal.
  If observation failed, the guardian attempts to stop the child once before
  its single `Wait` starts, while the unreaped child's PID cannot be reused.
  A failed `Wait` without child status proves no exit. Keep the scope and
  owner lease until the observed identity is absent or, when observation
  failed, the kernel proves no live process occupies the original PID.
  Only then may the guardian record that `wait-error`.
  A validated, durable child-`Wait` winner that differs from the guardian's
  observation satisfies the disposition requirement; the guardian keeps it and
  reports an invariant fault.
  A crash recovery resumes this order; it never infers termination from a
  queue row, a worker exit, or a missing control connection. A native-scope
  collision enters that same recovery transition under the existing owner
  lease. After any ambiguous create-once write, the transition owner applies
  the [canonical create-once classification](#ambiguous-create-once-writes)
  before advancing; unreadable evidence retains the scope and fails closed.
- **Cooperative Owner Loss**: A cooperative scope may prove emptiness only
  while its exact live guardian owns the scope. After that owner is lost,
  recovery may terminate durable launch identities and connected descendants,
  but it reports unverifiable state and never publishes termination. A
  previous-boot record is the exception because the boot identity proves that
  no process from that scope can still exist.

### Forbidden-signal policy

- Direct process signals and process-group operations are prohibited outside
  `internal/lifetime`. Only the verified guardian lifetime implementation may
  use them; adapters, runners, tests, and external tools use the guardian
  boundary.
- The sole exception permits a repository acceptance driver to force-reap only
  a control or fixture subprocess it started directly, after its cooperative
  release and bounded wait have failed. Before that reap, a timed-out Delegate
  control command may be asked once for its runtime stack dump (`SIGQUIT`) under a
  short bounded grace; the reap still follows if it has not exited. It must
  report the acceptance failure and retain diagnostic state. This narrow process-ownership cleanup never
  applies to a provider, worker, supervisor daemon, or native task scope and is
  never terminal task evidence.
- Acceptance artifact deletion requires an invocation-created directory token
  containing the exact directory and parent identities. Cleanup uses that
  verified parent boundary, rejects replacement, and never treats a
  shared/default parent or an unpinned pathname as disposable authority.
- `exec.CommandContext` is prohibited because its cancellation implementation
  defaults to `Process.Kill`.
- Nonzero `exec.Cmd.WaitDelay` is prohibited because its timeout mechanism
  defaults to process termination.
- **Controlled Subprocess Execution**: Use `exec.Command` with argv slices,
  explicit working directory, no shell reparsing and owned pipes. Each
  successful `Cmd.Start` has one `Cmd.Wait` owner. Only
  `internal/lifetime/testsupport/orphan.start` may use `os.StartProcess`
  and release the handle for a fixed, finite test descendant whose parent
  must exit first. It passes files directly and starts no command I/O
  goroutines. The outer fixture still owns release and proof of that exact
  descendant's exit. Releasing a handle never proves termination.
- **Wall-Clock Deadlines and Cancellation**: Every new task explicitly selects a finite positive wall-clock budget or unlimited execution. Unlimited execution has no wall-clock expiry and remains supervised. Finite expiry and a durable user cancellation route through the guardian, which terminates its registered scope and records empty-scope proof before the task may be reported ended. A provider that can neither go on nor close by itself is stopped through the same guardian path with the `recovery` cause ([blocked provider](adapter-contract.md#blocked-provider)). A canceller may mutate the Pueue row directly only while it holds the task's lifetime-owner lease, which proves that no guardian can own or launch the provider concurrently. Pueue stop requests remain scheduling evidence, not native termination authority. Token or dollar ceilings and raw argv are rejected before admission.
- **Bounded Event Loop**: The runner owns a bounded, explicit set of goroutines for stdout/stderr capture, Wait, and supervisor deadline observation. The root runner is decoupled from caller/dispatcher context cancellation.

## 4. Supervisor Admission Ordering
- **Stage Before Launch**: Ordinary tasks and fresh inspections enter Pueue
  as exact `Stashed` rows. The application publishes the numeric supervisor
  receipt before enqueueing that row. Pueue cannot start the worker before this
  commit.
- **Mark After the Gate**: The create-once submission marker (an ordinary
  task's `submit.json`, an inspection or workspace submission guard) is
  published only after the supervisor gate and staged capability prove, under
  the queue identity lease, immediately before the add starts. A failure
  before that leaves no marker, so the same task can be submitted again and the
  gate proof repeats. A marker with no row and no receipt means admission is
  unknown: it is reconciled only, never removed and never added again. An
  inspection guard claim that returns an error, even a stage-cleanup fault
  or uncertain durability after its link, grants no permit, so that attempt
  adds nothing. An inspection or workspace operation that loses the claim
  to another submitter may observe the winner only after a clean release.
  Any accompanying lease or cleanup error reaches the caller. A later
  attempt only observes the claimed guard. With no row, admission fails
  closed at expiry without submitting a duplicate.
- **Exact Recovery**: A failed receipt commit or uncertain enqueue keeps the
  same row and consumed submission permit. Status or replay may revalidate and
  enqueue only that numeric row; no recovery path issues another add. A row
  already queued or running is accepted as a recovery race only when the
  application already has its matching durable receipt. A matching queue
  row cannot clear a local inspection journal failure. A failed write,
  proof or unlock during receipt or launch checks stops that attempt.
  A stage cleanup fault alone after a durable write is diagnostic. Report it
  and recheck launch permission before enqueueing the receipted row. A
  verified terminal race can instead be resolved from the journal. For a
  legacy worker that succeeded, a missing completion can still arrive. A
  completed result requires its matching start. A missing start or failure
  to publish the exit observation grants no maintenance authority for that
  result.

## 5. Durability, Staging, and Filesystem Placement
- **Durability Algorithm**:
  1. Acquire maintenance shared lock.
  2. Create unique stage file with `O_CREATE|O_EXCL|O_WRONLY` (mode 0600).
  3. Write data, barrier file content (`f.Sync` on Linux, `F_FULLFSYNC` on Darwin), close writable file descriptor before linking.
  4. Hard-link stage file to final destination name (`Root.Link`).
  5. Unlink only this attempt's stage file.
  6. Barrier the destination directory. Publication succeeds only after this
     one barrier, which makes both the destination entry and the stage removal
     durable. A failed unlink still attempts the barrier and is reported with
     `task.ErrStageCleanup`; a caller whose retry later finds the record durable
     still reports that cause; readers ignore the orphaned stage file. A
     failed barrier leaves publication uncertain, so lifetime replay and owned
     recovery repeat the record directory's barrier under the owner lease
     before acting on any visible record. An `EEXIST` loser removes its
     own stage and barriers the directory, which also repairs a winner whose
     publisher stopped before its barrier.
- **Reading published records**: a record is visible from its link and durable
  only after its directory barrier, so visibility alone grants nothing. A
  reader that acts on a record proves it first: it refuses or repeats a
  submission or start, reports a task terminal to a mutating command, admits
  a successor or a gateway-origin task, terminates on a user stop, claims or
  releases a session, releases custody, removes a queue row, captures a
  workspace, retires a task or its remote bytes, activates a root feature,
  replaces the root context, selects a supervisor migration target from
  inspection migration proposals, stores a scheduled result or writes a record
  derived from it. A permanent launch refusal proves the termination it rests
  on, and a creation that publishes nothing proves the prepared set it found.
  Existing dispatch proves a saved request before restoring its workspace
  capture obligation or refusing a conflicting replay. A concurrent winner
  can acquire a submission after the original conflict. Recovery proves
  any new record on which its own refusal depends. When ordinary admission
  repairs an incomplete matching preparation, it uses the validated brief
  bytes, including inline input. Existing-only reconciliation cannot repair
  missing preparation by creating a task.
  A submission receipt proves admission. A later outcome needs its own
  proof before dispatch can report it. The same rule covers a publication
  discovered during cancellation, successor handoff or settlement confirmation.
  A cancellation that races a terminal result retains independent cleanup
  faults and their release handles.
  An admission refusal based on a saved predecessor proves those records,
  including an inherited path binding that conflicts with the new working
  directory. An error in the successor's own options needs no such proof,
  even when both failures share an error class.
  No positive answer is returned beside a failed proof. One barrier of a
  directory, issued after its records were read, proves every record read
  from it; a failed barrier is `prooferr.ErrUncertainDurability`, no effect
  follows, and a retry repeats the proof. That failure keeps its own class:
  it is never reported as corruption, absence or a migration requirement. A guardian that cannot prove a visible user stop keeps supervising
  the work and repeats the proof at its next poll. A runner does the same with a
  visible stop before it ends an interactive turn. Absence is never proven by
  a barrier and stays guarded by the family's lease. A missing dependency
  does not make its parent absent. A stop request with a numeric target
  requires its supervisor receipt. A sealed outcome requires its referenced
  payload and streams. A refused open of the outcome reads no winner. Once
  read, the outcome must be proven before reporting a symlink in its payload
  or streams. If a dependency is missing, an acting reader proves the parent
  before reporting the evidence fault. A comparison across the stop and task
  directories proves both before reporting a mismatch.
  An acting recheck proves the original task records and any cached report
  it uses in their respective directories. Settlement confirmation proves
  a closure that arrived after preparation before reporting it as terminal.
  Preparing a challenge and diagnosing a busy runner grant no authority.
  Claims and releases prove the session records they rely on under their
  lock. A different witness can validate an existing handoff. If no witness
  matches and a required read failed, keep the read error so a retry can
  resolve the same release. A scheduler that cannot prove a late publication
  discards the collection verdict and records no result or release that pass.
  A report of current state, such as `status`, `collect`, continuation and
  recheck offers, history,
  maintenance assessment and workspace or checkpoint descriptions and
  listings, reads the same records and issues no proof; `collect` reports an
  already published outcome as read, while the session release and the
  scheduled result prove it themselves. A successful remote `status`, `collect`
  or `events` can update its observation cache only after proving the intent
  record it derives from. Cache failure is diagnostic. Private queue status can
  also publish a derived snapshot to share with overlapping readers. Its file
  and directory syncs publish that cache and grant no authority over the records
  it describes. If publication fails, the caller keeps the fresh snapshot only
  if discarding the cache succeeds. An open that may
  create a lock initializes it with a barrier of the lock file and of its
  directory, also when it finds an existing lock, whose creator may have
  stopped before its own; reopening an existing lock issues none and never
  creates it. A lock whose loss costs only its re-creation, such as a control
  lifetime owner lock, is reopened first and created only when absent.
  Neither is such a proof. In a control journal the
  transaction owns this proof: records it reads or verifies are made durable
  (a listing of names other than the journal's own lock counts once a
  refusal, a write or an explicit proof rests on it; a listing alone proves
  nothing) before its
  next write and before it returns, a callback proves them itself before an
  effect outside the journal, and an observing transaction neither syncs nor
  writes. A failed proof stays failed for the rest of the transaction; a retry
  needs a new transaction. A callback returns a value it decided as data
  (`taskdir.ControlValue`), and the caller receives it only after the final
  proof; a verdict decided from its reads, such as a different winner or a
  conflict, is likewise returned only after that proof. Every positive
  comparison read, whether it matches, differs, is oversized or decides a
  stage or `Put` winner, is counted before its verdict, so the next proof
  covers it. When the final proof or a `tx.Refuse` proof fails, the caller
  receives that proof failure once plus only the branches of the error that
  the transaction marked with `tx.Independent`; every verdict, value and
  unmarked join is withheld. The record store marks its primitives' own
  native faults with `tx.IndependentNative` (a read, `Put` cleanup or
  commit, a name listing, a launch inventory, a cache removal, a comparison
  fault), and so does store-root pinning. It marks only when every leaf cause
  is a native fault: absence, a refused symlink, an evidence fault and an
  identity mismatch are never marked. A label is applied outside the mark,
  as in `prooferr.Classify(class, tx.IndependentNative(io))`. Inside the store, a
  raw `tx.Independent` is used only by `IndependentNative` itself. Unsafe
  metadata that a barrier's reopen meets on records already validated is a
  classless diagnostic beside `prooferr.ErrUncertainDurability`, never an
  evidence fault. A refusal that rests on a listing proves that listing.
  Another owner may mark only a genuine external, I/O or cancellation fault
  raised while a positive read is unproven, and is registered in the guard.
  The remote send-marker reader also marks `ErrAcceptanceUnknown` when it
  cannot read or prove the marker. An earlier send remains possible regardless
  of its contents. Reconcile the same request without another admission.
  `prooferr.JoinOutcome` removes disputed verdicts even inside joined causes,
  preserving independent faults, diagnostics and typed cleanup handles.
  `prooferr.RecordObservation` scopes a disputed absence or symlink refusal to
  the record read. A barrier or external I/O failure keeps its own cause.
  `prooferr.Classify` attaches a protected class only when no cause carries
  `prooferr.ErrUncertainDurability`, `prooferr.DecisionIs` never decides a class
  beside it, and `task.RecordAbsent` never reports absence beside it. The
  [durability architecture guard](../../docs/architecture.md#durability-architecture-guard)
  enforces these owners. A journal handle opened for a report refuses its record writers, so
  a value read through it cannot authorize a durable change. The private supervisor record store applies the same rule through
  its own acknowledgement: its submission gate acknowledges once per accepting
  call, after its last read, and a refusal issues no barrier. Legacy recovery
  proves a valid final binding and configuration before comparing them with
  the pending publication or removing its journal. An inspection group head
  reached through a migration edge is proven before a supervisor transition
  acts on it. An unmigrated head is proven by its root request. A
  successor inspection journal is created only behind a completed, proven
  edge.
- **Independent record batches**: records that are each valid alone, such as a
  task's prepared `brief.md`, `task.json` and `meta.json`, may share steps 4–6.
  Each record keeps its own file barrier and create-once link. All stages are
  written and barriered before any link, and one directory barrier after the
  last link covers every link and stage removal. At the first cancellation or
  failure, the records before the failing one that were written,
  file-barriered and linked stay published under that barrier; every later
  stage is removed. Never batch a record with one whose durability it depends
  on.

### Ambiguous create-once writes

This rule applies to every create-once durable record, including intent,
registration, worker, launch, termination, completion, supervisor receipt, and
terminal evidence. When a write can have reached storage but returns an error,
the canonical transition owner holds or reacquires that transition's named
owner lease and reads through the same production store before taking another
action. The read has exactly four classifications:

- **Absent**: replay the exact original candidate through the create-once path,
  then read and verify the committed winner before advancing. Another ambiguous
  result re-enters this classification; it never authorizes a new candidate.
- **Matching**: verify that the durable winner exactly matches the original
  candidate under the record's canonical equality contract, including every
  required identity and content field, then continue from the post-commit
  transition.
- **Conflicting**: preserve the existing winner, report an invariant fault, and
  do not overwrite or substitute it.
- **Unreadable**: fail closed, retain owned resources and recovery evidence, and
  report the unresolved record without replaying or advancing.

Only an authoritative read from that production store may establish absence.
A write error, cache miss, missing queue row, process exit, or failed secondary
observation must never be interpreted as absence.

- **Task History Retention**: Only the `tasks prune --apply` transaction removes
  task history. Users request a single apply or opt in to automatic cleanup
  through a session age or an explicitly saved root policy. Manual runs
  never update that policy. The scheduler host owns its policy and progress
  under its host lease. Every apply holds the same nonblocking retention
  lease on the pinned root from before inventory through reclamation and
  cleanup. Never run older independent writers that ignore this lease
  concurrently. Each batch holds the root bootstrap
  EX when the root has one (automatic runs require it) and stops without
  mutation while a private supervisor transition is pending or unreadable. It
  removes history only for a task whose closure and every dependency fact are
  positively proven while it holds the task's admission, lifetime and run
  exclusions (after maintenance SH, any session EX and the per-ID namespace
  leases). It first commits the create-once `.retention/ids/<task_id>.json`
  record, then renames the directory into `.retention/trash/` and reclaims it
  only when that record's identity matches. The record permanently fences the
  ID: creation and launch refuse it, and readers report `task_pruned` only when
  a valid record exists. The record is never outcome, handoff or new-release
  authority. Its root feature `task-retention-v1` is one-way. No other owner and
  no manual step deletes or moves task directories.
- **Filesystem Capability**: Filesystems are not rejected by type name. Admission probes the required file, directory, hard-link, sync/barrier, and lock operations; a root is refused only when one of those operations cannot be proven.
- **State Root Isolation**: Task state root and workspace must never overlap in either direction. Admission also rejects overlap with declared provider runtime roots. Native provider configuration and extensions may grant wider access; these placement checks do not establish an independent sandbox.
- **Advisory Locks**: Stable advisory locks (`.admission.lock`, `.run.lock`, `.inbox.lock`, `.maintenance.lock`) use `flock` on dedicated inodes without unlinking or passing file descriptors to child processes.
- **Git Topology Lease**: Managed worktree add, list, unlock, and remove each
  hold one exclusive lease on the canonical Git common-directory inode. This
  leaf lease is separate from private state locks and uses their shared lock
  acquisition machinery. Its descriptor is transferred to the native Git
  command so helper exit cannot release the lease before Git exits. The
  execution runner remains the sole subprocess owner. Provider turns and
  content capture do not hold this topology lease.
