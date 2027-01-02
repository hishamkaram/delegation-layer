# Architecture

Delegate manages the local lifecycle of a bounded task run by an installed
agent CLI. Remote requests route to that lifecycle on the destination. Request
storage, scheduling, native execution and result publication have separate
owners. Adapters describe and interpret provider turns; the shared
runtime owns launch, supervision and publication.

| View | Interactive | SVG | PNG |
| --- | --- | --- | --- |
| Components and owners | [Explore](../diagrams/components/index.html) | [Light](../diagrams/components/light.svg) · [Dark](../diagrams/components/dark.svg) | [Light](../diagrams/components/light.png) · [Dark](../diagrams/components/dark.png) |
| Task lifecycle | [Explore](../diagrams/lead-interface/index.html) | [Light](../diagrams/lead-interface/light.svg) · [Dark](../diagrams/lead-interface/dark.svg) | [Light](../diagrams/lead-interface/light.png) · [Dark](../diagrams/lead-interface/dark.png) |
| Terminal task browsing and effects | [Explore](../diagrams/terminal-workbench/index.html) | [Light](../diagrams/terminal-workbench/light.svg) · [Dark](../diagrams/terminal-workbench/dark.svg) | [Light](../diagrams/terminal-workbench/light.png) · [Dark](../diagrams/terminal-workbench/dark.png) |

Editable sources: [components](../diagrams/components/architecture.json),
[lifecycle](../diagrams/lead-interface/sequence.json), and
[terminal workbench](../diagrams/terminal-workbench/architecture.json). This page owns the
implementation overview. The packaged [command reference](../skills/agent-integration/references/command-reference.md)
and [result handling](../skills/agent-integration/references/result-handling.md)
own shared public procedures and response decisions.

## Terminal frontend and command syntax

`cmd/delegate` routes `tui` to `internal/tui` and `attach` without `--json` to
`internal/tui/attach`; ordinary
commands remain in `internal/app`. The terminal frontend composes typed
`app.Workbench` operations, not a shell or a subprocess copy of the CLI. Its
feature packages (`tasks`, `teams`, `schedules`, `system` and the System resource
packages) own presentation/forms; existing lifecycle/catalog owners keep policy,
validation and writes. `internal/app/command` owns typed lexical routing and
help rendering. One application command tree binds the actual flag registrars,
validators and help metadata. Help/defaults do not come from a parallel catalog.

`internal/tui/session` owns operation registration and shutdown. Cooperative
reads receive the session context; effects retain their existing owner deadline
and outlive navigation/read cancellation. Explicit status/collection and other
write-capable or uncancellable observations are effects. Completion from an old
view stays in operation results rather than replacing the current view. A
retained-cleanup result blocks further effects on that root; force exit reports
reconciliation references rather than replaying work or cancelling tasks.
`internal/tui/internal/host` runs one screen in the terminal for both commands:
signals, orderly shutdown, terminal restoration and unresolved work. It reports facts;
each command maps them to its own exit codes. Both show the same
`internal/tui/conversation`; in the workbench `internal/tui/workbench/internal/beside`
decides which task it shows and whether the keys go there, and only the person
changes that.

A person's `attach` hands over to the selected release when one exists and is not
older. `internal/app/installationupgrade/viewing` decides that, and whether this
process may also start a task. Neither decision registers a root, applies an update or
stops a task.

`internal/history` owns a disposable, metadata-only SQLite search cache outside
the execution root. It reads through validated taskdir read-only APIs and
canonical passive local/origin-cached observation owners. A stable OS lease
selects one catalog writer; every opener retains a cache-use lease until its
connections close. Metadata batches interleave bounded observation batches;
readers see committed pages while coverage grows. Only a completed,
source-revalidated metadata pass without unresolved record/enumeration faults can
reconcile individually confirmed absent rows. Reported junk entries and partial
admissions without a request may coexist with completed discovery; they do not
prevent reconciliation of other records confirmed absent. Rebuild
needs exclusive cache use and replaces only the cache files, never source data
or stable lock files. Root replacement invalidates the source binding.

Task rows preserve independent admission/liveness/publication and dated
observations; background browsing neither repairs nor publishes. Live remote
inspection is explicit, with no background SSH. The scheduler's passive reader
uses read-only SQLite connections and deferred transactions, rejects unsupported
journal state, and never initializes/migrates/repairs storage. Cache WAL belongs
to the separate disposable history database, not the scheduler database.

See the [terminal guide](terminal-workbench.md) for public actions, cache privacy,
search coverage and shutdown limits. These frontend/cache additions preserve
the runtime owners and task lifecycle shown in the existing diagrams above.

## Setup and passive readiness

The npm `setup` coordinator owns ephemeral progress only. Existing CLI
installation, skill storage and routing transaction owners retain their writes;
setup validates first, observes the selected installed CLI through `doctor`,
then refreshes plans before publication. No setup registry or readiness cache
is introduced. Provider accounts and native settings remain provider-owned.

`internal/app/doctor.go` composes installed-role filesystem observations,
resolved-root and persisted-binding reads, and optional static admission checks.
It reads existing scheduler compatibility through the scheduler storage owner
without initializing/mutating storage, probing supervisor liveness or entering
the task launch/publication lifecycle. Scheduler findings stay advisory and
separate from the installer-facing top-level issues/exit policy. The existing component owners and task sequence
therefore remain unchanged in the diagrams above.

## Guarded connector boundary

The [local connector contract](connector-contract.md) adds guarded public CLI
operations through `internal/app`. `internal/taskdir` retains root/context,
namespace refusal and immutable origin-generation evidence under maintenance,
admission/lifetime/run exclusions and a short root-wide namespace mutation lease.
The mutation lease separates recovery membership changes from live guardians'
longer maintenance ownership. All task creators enter the same
store boundary before preparing files; there is no separate task engine or
connector database. Receipts and inventory derive from canonical requests and
refusals. Execution closure uses the existing pure lifetime resolver and exact
owner evidence, while `internal/resultread` streams complete verification before
releasing bounded bytes or publishing an ordinary result to a new caller-owned
file through private staging. Saving leaves canonical task evidence read-only
and never overwrites an existing destination. Guarded runners retain project
constraints in the existing runner lease. Legacy physical bindings retain their
checks. For path bindings the authenticated child launch gate selects the current
approved path
after authorization and changes directory through its own descriptor. A running
command keeps that cwd; later replacement or removal alone cannot invalidate
its accepted output. Root identity, process and capture evidence stay strict.
Native continuation inherits the same path constraints without copying Gateway
correlation. Existing lifecycle and terminal frontend owners in the diagrams
remain unchanged.

The native-parity candidate adds explicit device-path constraints alongside
restricted workspaces. Native owns OS path resolution and byte-safe canonical cwd;
the SDK profile owner owns access mode/revision and checks policy through Start
and unreleased output. Persisted device/byte-path records require the explicit
root feature/cutover; advertising executable support cannot activate an old root.

`internal/taskread` composes passive task/history, interaction, log/result and
closed catalog readers through existing owners. `status --observe-only` adds a
bounded current supervisor observation without repair, resume, launch, signalling
or publication. Root-only task read selectors authorize no mutations. Provider
activity, queue state, accepted publication, stop intent and closure remain
separate dated facts. Closed tasks do not depend on a live queue. A refresh
failure can preserve independently validated prior facts as error context;
missing evidence never becomes a guessed task failure or provider-alive claim.

Native alone resolves `gateway-v2` omitted permission to `unrestricted` before
admission and records intent/effective configuration. Explicit choices and legacy
omission semantics remain exact; continuation inherits the saved permission and
provenance. Ordinary local CLI defaults stay read-only. Unsupported provider modes
refuse before preparation/launch. The filesystem access policy is independent of
provider execution containment and explicit execution budget.

## Remote execution boundary

[Remote delegation](remote-delegation.md) routes origin references over embedded
SSH to the destination's existing lifecycle. `internal/remote` owns protocol,
origin intent and connection retry decisions; `internal/sshconfig` and
`internal/sshtransport` own connection configuration/trust and channel I/O.
`internal/app/remotecommands` owns origin/destination command workflows through
narrow frontend ports. `internal/remote/payload` owns frozen input snapshots,
staging, output capture and transfer receipts; `internal/remotefiles` validates
declared bytes. `internal/remotedata` owns recorded byte-family paths and rooted
filesystem access. Taskdir byte leases fence upload/consumer registration against
retirement; immutable use records refer to consumers' canonical task and closure
authorities. Passive usage, previews and log snapshots acquire no execution
authority. Post-closure lifecycle consumers call payload capture directly;
collection never initiates capture. `internal/taskdir` retains all control-record
durability. Destination task/outcome records remain authoritative; no local
cache or transfer receipt grants another launch or renews the execution budget.

## Package boundaries

| Owner | Responsibility |
| --- | --- |
| `internal/app` | Compose commands, capture caller context and project CLI/typed workbench responses. |
| `internal/app/custody` / `internal/app/prunefacts` | Resolve and release lifetime custody / gather external facts for retirement. The command owns the maintenance lease and closes resources. |
| `internal/app/command` | Typed command syntax, routing and generated help; application callbacks bind actual flags and validation. |
| `internal/tui` and its feature packages | Terminal rendering, forms and consumer-owned ports over the application owners. |
| `internal/tui/presentation` | Pure terminal layout, table/column rendering and grouped detail presentation; no observation or mutation authority. |
| `internal/tui/session` / `internal/tui/browse` | Invocation operation/quit ownership / history handle and refresh scheduling. |
| `internal/tui/internal/host` / `internal/tui/attach` | Run one screen in the terminal until it has settled / the screen of `attach`. |
| `internal/tui/conversation` | One task as a conversation: layout, scrolling, writing and what a key does now. It saves nothing itself. |
| `internal/history` | Disposable metadata search, dated observations and elected cache writer; source stores stay authoritative. |
| `internal/teams/contract` / `internal/teams` | Pure Team definitions/default merging / the authoritative SQLite catalog, project identity and optional project-default references. |
| `internal/task` / `internal/taskdir` | Task values and validity rules / durable records and terminal publication. |
| `internal/task/prooferr` / `internal/task/submissionclaim` | Project verdicts under uncertainty / decide whether a lost submission claim permits recovery. |
| `internal/projecttoken` / `internal/connectorselect` | Encode and parse project identity / match recorded connector receipts and execution choices. The store owns the frozen bytes. |
| `internal/retention` | Pure task-retirement eligibility and per-invocation tallies; no I/O or clock. |
| `internal/provider` | Prepare provider launches and interpret native evidence through pure contracts. |
| `internal/provider/display` | The common form of provider output that people see. Each `internal/provider/X/display` converts one captured line to it, without memory of earlier lines. |
| `internal/attach` | Watch one task from saved records: starting place, cursor, order and proven end. It writes nothing itself; a function it is given saves the messages of `internal/attach/input`. |
| `internal/attach/input` | Turn standard input into messages: line limits, strict form and what is left of a line between two looks. |
| `internal/attach/conversation` | Turn the records of one watch into entries, open questions, delivery states and what the task takes now. Pure, bounded, and rebuilt for every watch. |
| `internal/attach/conversation/compose` | Turn a person's choices and text into one message that the task's rules accept. Pure. |
| `internal/app/attachcommand/watch` | Follow one task for a program or a person: same records, same messages, same failures. |
| `internal/app/attachcommand/submitter` | Save one message of a watch through the same entry point as `reply` and `steer`, in the root that is watched. |
| `internal/inputpoll` | One bounded wait and read of an input that can stay silent. `attach` and the connector's request reader share it. |
| `internal/provider/answers` | The one result format for a turn that gave several answers. Each provider decides what counts as an answer. |
| `internal/provider/acp/elicitation` | Translate ACP form questions to Delegate questions and checked answers back. It knows no provider; its `pending` package owns that each request gets one reply. |
| `internal/provider/acp/wire` / `internal/provider/acp/stdoutline` / `internal/provider/acp/accounting` / `internal/provider/acp/display` | Read and write ACP's JSON-RPC frames / say where a record lies in the captured output / read the token counts of a prompt answer / convert session updates to the common form. Each ACP adapter keeps its own turn rules. |
| `internal/provider/antigravity/acp` | One interactive Antigravity turn: setup, prompts, questions, its end and its answer. The live task and the interpreter use the same code. |
| `internal/inspection/group` | Group journal, generation chain and migration. The operation journal owns individual inspection attempts. |
| `internal/admission` | Coordinate required inspections. `inspectionbinding` matches saved requests, `inspectioncompletion` decides completion eligibility and `inspectionpoll` owns retries and polling deadlines. |
| `internal/tasklifecycle` | Create, submit, reconcile, collect and continue ordinary turns. |
| `internal/tasklifecycle/observe` / `internal/tasklifecycle/replay` | Report evidence and continuation offers without repair / compare a dispatch with its saved request. |
| `internal/tasklifecycle/handoff` / `internal/tasklifecycle/continuationfailure` | Establish predecessor release eligibility and wait for runner release / preserve the original refusal step and its cause. TaskDir writes session claims and releases. |
| `internal/tasklifecycle/collectionwait` / `internal/tasklifecycle/supervisorwait` | Bound collection polling and distinguish pending evidence / track supervisor uncertainty and wait for existing commands within the watch. |
| `internal/tasklifecycle/admissioncleanup` | Keep the store open while a cleanup owner still requires it and distinguish a retained failure from active work. |
| `internal/tasklifecycle/stop` | Cancellation, stop policy, control completion and immutable `Outcome`; callers supply the existing control-client opener. |
| `internal/supervisor` | Select bindings, recover generations, classify recovery reasons and authorize private-queue maintenance. |
| `internal/supervisor/scanread` | Select passive reads for reports, proof without a memo for acting readers, or proof with memo recording for maintenance. |
| `internal/supervisor/installation` | Installed executable and role selection through `ExecutableLookup`, `BootstrapPair` and runner resolvers. |
| `internal/supervisor/infrastructure` | Durable owner protocol, provenance, resident lifecycle and accepted launch authority. |
| `internal/supervisor/guisession` | macOS relay of an outside owner birth to a one-shot `gui/<uid>` launchd helper; owns `<root>/gui-session/` requests, claim/result records and their reaper. |
| `internal/macsession` | Read-only macOS security-session observation (`SessionGetInfo`); status is derived from its attributes. |
| `internal/app/infrastructurehost` | Captured invocation routing, installed-runner validation, preparation orchestration, saved bindings and retained Store custody. |
| `internal/pueue` | Execute supervisor control operations through its protocol boundary. |
| `internal/pueue/queueidentity` / `internal/pueue/cleanup` | Decode queue labels and compare rows / withhold failed cleanup candidates within a pass. Control revalidates under its lease before removal. |
| `internal/guardian` / `internal/lifetime` | Shared lifetime transition policy / native process-scope primitives. |
| `internal/execution` | Provider start, input transport, capture, wait and sealing. |
| `internal/workspaces` | Optional workspace lifecycle, reservations, capture reconciliation and release. |
| `internal/workspaces/worker` | Supervised Git/checkpoint actions, turn baseline/capture comparison, verification and bounded failure diagnostics. |
| `internal/resourceadmission` | Invocation-local host observations and the new-task pressure decision. |
| `internal/scheduler` | Schedule storage and recurrence policy; the application runtime composes due claims with existing task execution. |
| `internal/scheduler/command` | Definition construction, mutation decisions and uncertain-write readback over scheduler contracts. |
| `internal/remote/payload` | Frozen input bytes, staging, post-closure output capture and durable transfer receipts. |
| `internal/app/remotecommands` | Remote routing, enrollment, exchange, watch and transfer workflows over protocol, payload and frontend ports. |
| `internal/architecture` | Test-only type-aware guard for the durability rules; no production code. |

Consumer-owned interfaces keep decisions independent of storage and OS details.
The application retains CLI parsing, root/workspace/brief I/O, public response
projection and canonical lifecycle composition. Its `scheduling.go`, `remote.go`
and `infrastructure.go` adapters connect the corresponding owners; package
moves do not create another lifecycle authority.

`remotecommands.Client` opens validated root handles through
`retiredadmission.Stores`. Its `LocalCommands` port invokes canonical local
commands and includes `retiredadmission.Projection` for retired responses.
`watch.EnvelopeInspector` derives watch facts from the frontend's full
response decoder. `infrastructurehost.NewHost` receives store access and
custody, native migration and the typed hooks in `hostoptions.Callbacks`.
Its captured `Invocation` is shared across dependency copies; accepted launch
records still select executables, environments and resident guards. The
[architecture guidance](../agents/_data/maintainability-contract.md#architecture-guidance)
describes ownership and dependency design.

## Durability architecture guard

`internal/architecture` is a test-only package that checks the durability
rules in [delegation invariants](../agents/_data/delegation-invariants.md) by
type. Its private `wrapformat` package identifies the arguments wrapped by
`fmt.Errorf`, including indexed operands. The guard loads every production
package with `go/packages` and resolves calls and sentinels through `go/types`,
including facade re-exports, generic origins and method values. A load or type
error fails the guard, because a partial program cannot prove that a violation
is absent.

### Rules

- **classify:**
  - Composition (`classify/compose`): an `errors.Join` or multi-`%w`
    `fmt.Errorf` that puts a protected class beside a dynamic error, or beside
    U itself, must use `prooferr.Classify` to add a verdict or `prooferr.JoinOutcome`
    to combine existing results. A class named inside a composite error
    literal counts as that class.
  - Decision (`classify/decide`): an `errors.Is` on a protected class must use
    `prooferr.DecisionIs`. The exception is a U-excluding leaf predicate of
    `prooferr.AllErrorCauses`.
  - A class is recognized by name, through a local variable every
    assignment of which names a sentinel, and through a range over a known
    collection: a composite literal written in place or held by a local or
    package variable. A range binds map keys, map values or elements as
    written; a collection that is no such literal, or an element that is
    neither a sentinel nor nil, keeps the ranged variable dynamic.
  - Nested `errors.Join`, `prooferr.Classify`, `prooferr.JoinOutcome`,
    `prooferr.RecordObservation` and `%w` operands of `fmt.Errorf` carry their
    classes into the enclosing expression. For example, `fmt.Errorf("%w: ...", class)` is
    the class. Spreads from a visible variadic literal preserve keyed indices
    and gaps. An indexed `%w` selects its own operand, and `*` width and
    precision consume arguments.
  - `errors.Join`, `fmt.Errorf` and `errors.Is` are recognized when called
    directly or through a local function value, such as `is := errors.Is`.
    Direct conversions of functions and errors preserve their provenance.
  - Absence (`classify/decide`): in the durability packages, and in every
    package importing one or an extra record source such as the remote payload
    store, an `errors.Is` on `ErrNotExist` must use `task.RecordAbsent`. The
    exception is an error taken directly from a plain filesystem call. For a
    local variable, every path reaching the check must supply such a call.
    A later assignment in a different branch cannot clear a record error.
    Record absence uses `task.RecordAbsent`; where a reader labels absence with its
    own class, `prooferr.DecisionIs(err, fs.ErrNotExist)` (U-vetoed) is the
    accepted form.
  - Registry completeness (`registry`): every exported `Err*` sentinel in a
    durability package must be listed as protected or non-protected. The
    guard checks the marker against that classification. Use `prooferr.NewVerdict`
    for a protected leaf. A typed refusal implements `DurabilityVerdict()`
    itself so a native cause beneath it can still be recovered.
- **proof:**
  - Callback output (`proof/callback-output`): a proving transaction's
    callback returns its value as data. It may not assign caller-owned
    variables, including by `for outer = range`, or take their address,
    such as `tx.Read(name, &outer)` or `p := &outer`; use
    `taskdir.ControlValue`. A named function or method value handed to a
    proving transaction, directly or through a local variable, is a callback
    too, and may not write its receiver or package variables.
  - Before an effect (`proof/before-effect`): before a registered external
    effect, a function that holds a transaction needs a checked `tx.Prove()`
    on that same transaction, on every path to the effect, after the
    transaction's latest read. Checked means
    `if err := tx.Prove(); err != nil { return ... }`,
    `if tx.Prove() != nil { return ... }`, or the proof's error assigned and
    returned on by `if err != nil { return ... }` before the effect, with no
    write to it between, even inside a nested block. Any other condition, such
    as `err == nil`, is no check. A transaction field is one transaction per
    receiver: proving `b.tx` does not prove `a.tx`. Any call that receives the
    transaction is a read, as an argument, as its receiver or as the receiver
    of a method value called through a local variable
    (`read := tx.Read; read(...)`); so is entry, for a transaction a declared
    function receives. A read inside an argument to the effect itself invalidates an earlier proof.
    A literal's own transaction parameter is fresh. Effects
    include file or directory changes, process start and pueue mutations,
    called directly or through a local alias.
  - No rule checks how a verdict leaves a transaction. Withholding an
    unproven verdict is a runtime property of a proving transaction: when
    its final proof fails, the runner, such as `WithLock`, returns the
    failed proof with only the `tx.Independent` branches of the callback's
    error, and `tx.Refuse` returns its verdict only over a successful proof
    (`projectFailedProof`). An observing transaction proves nothing and
    returns its verdicts as a report. Runtime tests prove it:
    `TestControlTransactionFailedProofReleasesOnlyMarkedFaults` (taskdir),
    `TestSettlementIdentityVerdictIsWithheldOverAFailedProof`
    (supervisor/infrastructure) and
    `TestInvalidReferenceRecordIsAProtocolErrorOnlyOnceProven` (remote).
  - Independent mark (`proof/independent-mark`): `tx.Independent` marks a
    fault that survives a failed proof; `tx.IndependentNative`, used by the
    store primitives and root pinning, marks only when every leaf cause is a
    native fault. Only registered owners mark, each only with the mark it is
    registered for, so a raw `Independent` in an `IndependentNative` owner is
    a finding. The record store may use `IndependentNative` anywhere, but raw
    `Independent` only inside `IndependentNative` itself. The marked argument
    may not carry a protected class: named, in a composite literal, composed
    by `errors.Join`, `%w` or `prooferr.Classify` called directly or through a
    local alias, or held by a local variable. Mark the fault, then classify
    it:
    `prooferr.Classify(task.ErrEvidenceFault, tx.IndependentNative(ioErr))`.
  - `DurableForTest` is used only in tests (`proof/durable-for-test`).
- **authority:**
  - Passive readers are used only by registered observers or mode selectors
    (`authority/passive-reader`).
  - Raw task inspection (`authority/inspection-reader`) is confined to named
    observers and the preview branches of the remote and supervisor checks.
    `ReportContext`, which shows current state without reading the output, is
    confined to its own named state reports.
    The context-free entry point is fixture-only. A mutating command uses
    durable inspection or, when only publication matters, proves a visible
    publication or a refusal based on a record it read.
  - Report-only functions (`authority/report-only`) may wait for report locks.
    They may not prove, write (including `RemoveCacheRecord`), call a
    registered external mutation other than an open that creates and changes
    nothing, or read in a proving or caller-selected mode: the mode argument
    of a mode-taking read, called directly or through a local alias, must be
    the observing constant. A function that does any of these may not call a
    report-only function (`authority/acting-reader`).
  - Record barriers are unexported in `internal/taskdir` and the pueue control
    package, so Go visibility confines them; the guard does not re-check this.
  - Private submission authority is acknowledged only at its gate
    (`authority/submission-ack`).
  - The waiting run-lock acquisition is confined to callers that run after the
    runner has started (`authority/run-lock-wait`).
- **admission:**
  - Eager task submission publication (`admission/eager-publish`) and the
    eager inspection claim `ClaimSubmission` (`admission/marker-owner`)
    are fixture-only.
  - The staged add is sequenced only by `(*Client).addStagedAfterGate`
    (`admission/staged-add-owner`).
  - A submission marker or guard is claimed only by its final-consume callback
    (`admission/marker-owner`): a literal handed only as a call argument,
    directly or through a local variable used only as one. A literal invoked
    in place or through that variable, returned or stored, or a method value
    called through a local variable or a chain of local aliases, runs where it
    stands and is no callback.
  - Claims and submissions are checked when called directly, through a
    method expression, or through a local method value or a chain of local
    aliases of one.
  - A generic claim (`admission/generic-claim`) may not take a dedicated guard
    name, or a name that is not a constant.
  - Production submissions pass a non-nil gate (`admission/nil-gate`),
    including through a method expression. A gate is nil when it is the
    literal, a local variable whose every value is nil, followed through local
    aliases, or one whose last unconditional assignment before the submission
    is nil.

Package-level variable initializers and every `init` function, even several
in one file, are checked like function bodies. The
loader runs with `-mod=readonly` and never rewrites `go.mod` or `go.sum`.

### Limits

The guard is syntactic and per function. It does not prove:

- calls it cannot resolve statically: an effect function passed as a
  parameter, interface dispatch, or a function value from another scope;
- provenance across functions, arbitrary custom `Is` implementations or
  path-sensitive changes in a loop. Visible assignments, including those to
  range variables and package variables in this function, are conservative;
- that a transaction primitive, such as `tx.Verify` or
  `VerifyStageRecord`, counts its own reads before it returns a verdict:
  that accounting is the record store's responsibility and is proven by its
  own tests, not by this guard;
- that the failed-proof projection withholds every verdict: that is a
  runtime property of the transaction runners, proven by the tests named
  under the proof rules, and it covers only errors a runner returns, not a
  value a callback leaks through caller-owned state
  (`proof/callback-output` checks that);
- that the causes joined beside a class are semantically independent, or
  that a fault marked by `tx.Independent` is really independent of the
  records read; a protected class reaching that mark through a helper's
  result, a parameter or a field is not seen;
- that every `tx.Independent` mark of a registered owner has a regression:
  registration is per function and mark, so once an owner is registered for
  a mark, every use of that mark in it is permitted, including uses no test
  covers. For example, a test of a failed snapshot open does not exercise
  the root close in that same function. Check individual fault paths in
  the owner's tests and the coverage notes in `permission/rules.go`;
- path-sensitive dominance beyond block structure: a proof is accepted when a
  preceding statement of the effect's block or an enclosing block proves;
- code in build configurations other than the one loaded (the host's
  `GOOS`/`GOARCH` and default tags).

Those remain review obligations; each rule's fixture shows the direct form it
does catch.

### Running it

```sh
go test -count=1 ./internal/architecture
DELEGATE_ARCH_REPORT=1 go test -count=1 -v -run 'TestDurabilityArchitecture$' ./internal/architecture
```

The first command runs the guard against the module. It also runs the fixture
module under `internal/architecture/testdata/mod`, which has a flagged case and
a corrected twin for each rule. The second command prints the full inventory
with counts per package. The guard is part of the ordinary `go test ./...`
suite.

### Registering an owner, observer or exception

Start at `internal/architecture/registry_test.go`. It composes the policies in
`internal/architecture/internal/`. Use module-relative names
for functions and sentinels, such as `(*internal/taskdir.ControlDir).WithLock`.
A restriction can grant a package ownership when its primitives share
that responsibility, as `internal/taskdir` does for `IndependentNative`.
Record the reason on the entry or on the group sharing the rule. Changing
an owner here is an architecture decision.

- **Exception:** add `exception{rule, fn, why}` to `exceptions()` when one
  function needs a result that the rule's general form cannot express, such as
  a proven winner beside its conflict.
- **Observer or mode selector:** use `reading/access.go` for report-only
  functions (`Observers` or `InspectionReports`) and `ModeSelectors` for a
  choice between passive and proving reads. Note which branch reads passively.
- **Journal writer:** register the operation and its owning packages in
  `journal/grants.go`. The registry derives both the write restriction and
  the observer check from the grant.
- **Independent-fault owner:** add the function to the callers of the
  `proof/independent-mark` restriction in `permission/rules.go` for the mark
  it uses. Use `tx.Independent`
  for an I/O, external-effect or cancellation fault raised outside the
  journal while a read is unproven, `tx.IndependentNative` for a store
  primitive's own native fault, such as a root pin's. Note the rationale and
  the regression that fails the proof and keeps the fault.
- **Plain file helper:** add the function to `plainFiles` when a module helper
  only opens or creates plain files. A standard-library function or
  interface method used only for plain files, such as `(io/fs.FS).Open` and
  `io/fs.Stat` for cgroupfs reads, is listed the same way.
- **New sentinel:** use `Classes` in `errorcatalog/sentinels.go` for a protected
  class or the matching reason group in `NonProtected` for other sentinels.

A registry entry that no longer resolves fails the guard. So does an exception
that excuses no finding, an owner that marks nothing, and an exported
sentinel that is not listed. A stale entry
must be removed, never kept.

## Ownership boundaries

A normal task passes through these boundaries:

1. Validate the request and canonical workspace; check new-task resource pressure.
2. Resolve the provider profile and prepare the private or explicitly selected
   external supervisor. Run admission inspection where the profile requires it.
3. Persist immutable request, brief and metadata. Stage one supervisor row,
   persist its exact receipt, then enqueue that row. One control owner,
   `(*Client).addStagedAfterGate`, sequences the gate, queue lease, final
   consume, add, receipt and enqueue for ordinary and inspection submissions.
4. The guardian registers the task's native scope and starts its managed worker.
5. The worker reconstructs the recorded contract and performs fresh runtime
   checks before starting the provider once.
6. Observe provider completion, finish captured streams and declared artifacts,
   seal evidence and evaluate the recorded result predicate.
7. Publish the terminal outcome. Later observation reads or recovers that
   publication; another conversational turn is a separate linked task.

The plugin's SessionStart bootstrap precedes this lifecycle. It makes the
control CLI available; it does not own task admission or execution.

### Shared default state

`internal/config.ResolveDefaultRoot` owns the OS-default execution location;
`internal/tasklifecycle.ResolveRoot` selects it when `--root` is omitted and
canonicalizes the path. Ordinary agent and manual CLI commands use that same
resolver under the same native user/configuration context, independent of cwd.
Each schedule's project is its saved `--cwd`, not another state-root selector.
An explicit nondefault root remains separate; existing task identities and
evidence stay at their recorded locations. See the
[operator root guidance](cli-reference.md#advanced-explicit-and-historical-roots).

### Optional Team selection

The [Teams guide](teams.md) owns public configuration and selection rules.
`internal/teams` owns mutable definitions, per-Team revisions/tombstones,
immutable catalog identity and project-default references. Only explicit CLI
mutations write them. Passive reads do not create, migrate or repair the catalog.
Its user-configuration location is independent of execution `--root` and provider
launch environments.

`internal/task` owns selection intent and admitted context as pure task evidence.
`internal/tasklifecycle` consumes a narrow Member resolver supplied by app
composition. For a definitely new task ID, it reads a committed Member once
before workspace provisioning and merges caller choices through the pure
contract. Project identity comes from the canonical source workspace through
the existing Git owner; a prepared linked worktree is revalidated before launch.
Existing-ID recovery adopts the saved request, including a concurrent creation
winner. No-Team requests and exact-session continuation do not read the catalog.

Passive project Git probes use `execution.RunIsolatedCommand` in a dedicated
one-shot helper, so the CLI/scheduler process neither calls `BindOwnerProcess`
nor becomes a subreaper. The helper owns native process-group identity and
cleanup on deadline or caller disconnect. On Linux, only the helper's
`Cmd.Wait` collects the direct child's exit status. The helper keeps tracking
and stopping descendants during that wait, then reaps adopted children before
reporting successful cleanup. The parent drains the streams and waits for the
helper without creating a task, supervisor, execution root or journal. This
read-only probe uses the cooperative backend to avoid unrecoverable cgroup
allocation. Task and guardian backend selection is unchanged.

The existing task create-once boundary remains execution authority. Admitted
context records the catalog ID, scoped target, revision and explanatory Role
information; it does not become a second settings store. Dispatch/status/collect
project that context from saved task evidence, without refreshing the catalog.
Schedule definitions pin a catalog instance and preserve raw caller choices;
each new occurrence uses this same resolver. Existing task IDs keep immutable
settings. See [scheduler upgrades](cli-reference.md#scheduler-upgrades) before
introducing new targeted definitions to a resident scheduler.

### Caller context and native settings

Composition captures the caller's environment without changing process-global
settings. Preparation resolves the provider through that selected context and
filters its launch environment according to the adapter. Native settings,
extensions, authentication and session storage remain provider/user-owned.

An admitted task reconstructs from its own recorded context. A historical record
that never saved context retains its documented fallback; an explicitly saved
empty context stays empty. A new continuation instead uses its current caller's
context while retaining the predecessor's permission, workspace and exact native
session. It does not copy the predecessor's settings or credentials.

The saved supervisor binding remains authoritative. Caller environment cannot
silently retarget a private predecessor; an explicit supervisor option retains
its documented precedence. Supervisor control has its own bounded environment,
separate from provider launch variables.

### Runtime-only transition ownership

Managed runtime-only admission records the required capability contract, not a
claim that a provider has already passed a live probe. The supervised worker
checks required native behavior inside the task's budget. Other profiles,
custom runners and historical records retain their required admission inspection.

The fresh launch must preserve the admitted permission, workspace, policy,
writable roots, predicate and artifact declarations. A runtime observation from
another task never grants permission to launch this one. Metadata stays immutable.

### Managed Git workspace lifecycle

Git isolation is optional. Ordinary tasks, including tasks in non-Git directories,
use the normal path without creating a repository. The workspaces coordinator
owns provisioning, use reservations, capture, release and recovery; adapters do
not manage Git subprocesses. The Lead owns verification and landing changes.

The shared Git common directory identifies the repository, including when the
source is already a linked worktree. Delegate serializes its worktree-topology
commands under that common-directory lease; provider turns and content capture
can proceed concurrently. External Git commands do not participate in this lease.

The application owns claim, lifetime, supervision and candidate publication.
`worker.ObserveTurnBaseline` and `worker.RunAction` borrow the existing supervised
scope; the worker owns Git actions, comparison and diagnostics. It does not
create a second deadline or publish the operation's terminal result.

Each managed turn captures a baseline immediately before provider launch. After
canonical provider/worker closure, a separate finite operation captures the final
tree. Evidence distinguishes the cumulative starting-base-to-final change from
the current turn's baseline-to-final change, and separately observes HEAD and
the real index. Intermediate commits do not replace the original cumulative base.

Private-index capture preserves the real index. Flag-only and intent-to-add edits
are observable; a stat-cache refresh or HEAD-only movement is not a content edit.
Task status describes its own use reservation; workspace status describes the
latest use. Capture receipts and retained recovery state do not rewrite the
provider outcome or extend its expired deadline.

Checkpoints reuse the same supervised helper runtime. Their owner publishes a
full-tree candidate and owned ref without moving HEAD, a branch or the real
index. Managed checkpoints are workspace uses; ordinary checkpoints own no
workspace reservation. Current availability is derived from recorded removal
attempts, and forgetting a workspace does not remove checkpoint refs. A
succeeded helper result is accepted only beside a registered native closure whose
bound worker `Wait` exited successfully; any other closure leaves it unavailable.

See the packaged [workspace and checkpoint guidance](../skills/agent-integration/references/workspaces.md)
for commands, capture limits, continuation and cleanup decisions.

## Private supervisor

Normal installation includes a private supervisor; callers do not configure
Pueue for ordinary tasks. Delegate creates state-rooted configuration and recovers
its saved binding as needed. A separately configured external supervisor remains
an explicit operator choice.

The [installed-executable rule](../agents/_data/product-boundary.md#installed-executables)
owns executable selection policy across runtime and contributor tooling. Current
bindings select installed paths and validate required behavior, configuration
and native owner/endpoint identity. New records carry an installed-path marker
and omit executable-content digests. Historical executable SHA fields remain
readable as recorded data; they do not authorize hashing the current program or
rewriting sealed task evidence. Queue/callback recovery uses the selected
installation and the existing generation transaction. These checks establish
selection and ownership, not immutable executable bytes. A passive admission
probe can use compatible installed transport when recorded executable paths are
missing or historical state copies. Transport selection keeps the published
generation authoritative; the probe does not start a daemon or rewrite it.

Private infrastructure starts through a per-root resident outside task lifetime
scopes. Its authenticated operations use the existing generation and task owners;
independently admitted tasks retain their own guardians and budgets.

A command becomes the starter of that resident by taking the root's exclusive
instance lease, which the resident inherits. A command that finds the lease
occupied joins the recorded start or contacts the recorded owner. While neither
is usable yet, it repeats its complete establishment every 200 ms until it can
join, contact or start, or until its time limit is near. Each try closes what it
opened and carries nothing over, so waiting equals arriving later. Nothing is
repeated after a command recorded a start of its own. Settled, expired and
earlier-boot records are never revived, and a runtime restart tries once because
only its own successor can complete it.
`internal/supervisor/infrastructure/startcontention` owns the one condition that
waits: the lease is occupied, no usable owner is recorded and no other fault or
failed cleanup is present. A command that joined the recorded start behind an
occupied lease reports the same condition when its wait ends, or the record
expires, before that start has an owner. The macOS GUI helper (preparation reason
`supervisor_start_in_progress`) and the resident of another root (owner reply
`starting`) return that condition to their caller, which projects it as
[retry advice](cli-reference.md#commands-that-need-the-supervisor-at-the-same-time).
Peers from releases without these two values reject them as an identity error
and create nothing.

`delegate supervisor stop-owner` stops only that resident's serving role. It
refuses while startup, an operation without its result yet or unresolved cleanup
prevents draining.
After draining, the resident closes its endpoint and releases its instance lease;
the existing startup settlement records this serving release. A resident that
started a still-live daemon stays in the same process to retain its actual
`Wait`. Serving release therefore permits replacement without claiming process
closure. The command reports those observations separately and projects the
selected startup's validated PID/start token for exact native observation. This
identity adds no closure claim or control authority. It neither stops Pueue nor
cancels tasks. See the [command reference](../skills/agent-integration/references/command-reference.md#supervisor-owner-control).

Fixture drivers build owned installations from source where sibling data or
quoted layouts are required. They execute other selected installations in place;
see [fixture installations](contributing.md#fixture-installations). Fixture tests
and source builds alone do not establish supported-host lifecycle acceptance.

An explicit same-binding runtime restart uses the existing private bootstrap
journal. Control owns its durable daemon phases; infrastructure owns resident
election, outside provenance, native Start/Wait custody and exact original-owner
closure. Restart custody is direct when the serving resident owns the exact
daemon's Wait. When that Wait was stranded in serving-released earlier residents
(issue #215), custody is qualified only by complete same-boot startup history in
which every live earlier resident has a validated serving-release fence, plus
authenticated endpoint-peer proof of the exact daemon. A qualified acceptance
records `historical_closure_required`; after shutdown and exact native absence,
control waits a bounded time for every earlier same-boot resident to exit before
committing `daemon_closed`, otherwise it stays pending. No Wait is transferred.
The application supplies root-wide canonical quiescence using its
already-owned Store. The CLI owns only correlation and public projection; no
task engine or task-outcome store is added.

The existing one-shot control owner supplies shutdown settlement evidence.
Only an actual external-owner Start failure, or a started control command's
natural nonzero exit with validated completion and successful owner Wait, can
turn an ordinary operational failure into pending. Its handled diagnostic stays
local to that control error, separate from the semantic error graph; it is not
included in the public response. Validation and prerequisite failures,
identity, configuration, capture, protocol and retained-cleanup faults remain
hard failures. Each acquired
bootstrap scope admits one runtime shutdown attempt. A new scope opens its own
descriptor and cannot acquire EX before prior managed command leases drain;
reconciliation still verifies the exact old native identity before retrying.

The caller-known original startup token precedes effects. Every transition
requires the current native generation grant and actual bootstrap EX. Only a
matching pending journal permits preparation-only records in the quiescence
scan; it never turns preparation into admission or closure. Under that fence,
explicit maintenance also visits canonical inspection and workspace journals
missing from the current queue. Recovery uses each journal owner; an unexpired
unstarted inspection waits for its recorded deadline. The lock is released
before stopping/waiting for the original resident. A successor must consume its
accepted outside context, preserve the full binding and register its own exact
native birth/Wait before readiness. Observation expiry retains same-owner
reconciliation; independent identity/storage/cleanup faults fail closed. Known
unstarted rollback and exact birth settlement may finish under the still-live
grant after observation cancellation, without launching work or exporting that
capability. Missing birth never authorizes another Start. The
[operator contract](../skills/agent-integration/references/command-reference.md#supervisor-runtime-restart)
defines the bounded retained receipt and compatibility limits.

When an accepted successor is canonically closed, a recovery resident can finish
the same original restart. The existing accepted successor/daemon tuple remains
the durable intent while qualified shutdown is pending. A live orphan daemon
requires a fresh complete queue snapshot and canonical root-wide authorization;
an already-absent daemon is reconciled from exact native absence instead of an
unavailable live snapshot. After exact daemon/endpoint absence, one guarded CAS
appends its closed-successor witness and clears only the current successor tuple.
The ordinary acceptance, Start, recorded birth, actual resident Wait and native
readiness path then creates the replacement. Original and retired daemon births
remain independently absent before Start. Matching inert owner sockets require
same-boot canonical closure and immutable socket identity; foreign sockets and
live owners remain fenced.

Closed witnesses belong to that same control-owned receipt, including `ready`,
until existing supported supersession; no cross-operation history store is
added. The chain is capped at 32 entries. Before shutdown and Start, capacity is
reserved for the prospective native birth; canonical writes remain within the
existing 1 MiB reader bound. Historical token validity is unchanged. The small
comparable birth-recorded observation is read knowledge, never native authority.
Safe empty-report pending, busy and timeout outcomes keep only the validated
same-From reconciliation callable; successful replies still name their replying
owner as successor.
Fixed diagnostic reasons preserve cause bits, pending/fault classification and
independent cleanup/storage faults. Old 0.10 records remain accepted, but released
0.10 rejects nonempty new witness fields until supported receipt supersession.
The original live-owner stall cause is not established by the owner-exit fault
model, and no automatic termination of an unresponsive owner is introduced.

One completed-generation record owns the active private supervisor. Startup and
migration take its exclusive lock; ordinary controls hold a shared generation
lease until their in-flight commands settle. A healthy endpoint can be reused
only after the owning binding and protocol checks pass. Installation changes
alone do not authorize terminating a live generation or replacing its records.

Migration is journaled and preserves task data. Existing-task observation can
remain permitted while new mutations are refused. Queued managed-runner repair
requires its recorded authorization; custom or ambiguous workers are not silently
rewritten. Public recovery instructions live in
[result handling](../skills/agent-integration/references/result-handling.md).

Private generation completion and inspection-edge preparation have separate
owners. Shared admission and continuation refuse an unprepared inspection edge.
Explicit migration and the installation-upgrade owner may complete that derived
edge after checking the canonical target, current queue and root-wide maintenance
quiescence under bootstrap EX. Historical upgrade completion remains read-only.
Gateway requests current admission readiness through a separate Native-owned
intent bound to the exact completed operation and canonical installation. Native
reuses its ordinary startup owner for runtime recovery, then completes the
derived edge without another Start or a change to private history. A different
current operation refuses before repair, even at the same executable paths.
Ordinary ensure retains the same preparation and routing-completion path.
Explicit migration can restart a stopped published current daemon before its
own checks. Unaccepted
inspection proposals cannot replace a connected completed private generation.

The application coordinator in `internal/app/installationupgrade` owns a
managed installation change. `internal/installation/activation` serializes
the per-user operation, preferences and root bindings under an exclusive
lease. A package descriptor proposes a release. The release reader checks
the distribution archive and the selector probes the installed roles.
Only the leased, granted operation may switch the selected directory.
The old directory stays available to existing consumers. Release directories
occupy disk until removed outside this workflow.

An offer can wait without fencing work. Preparation records the participants,
blocks new admissions and pauses producers before waiting or requesting
cancellation through the task owners. Installation and root owners recheck
the same operation under their own leases. Before a grant, a failed preparation
can restore the old selection. After a grant, replay finishes that decision.
The scheduler and Gateway retain their own stop and restart authority.
Before publishing a replacement scheduler epoch, the host records the exact
candidate, predecessor and operation in its journal. A later login can use
this record if the coordinator lost power before saving the new epoch.
An unpublished candidate cannot authorize a different host. The stop record
must match the host and epoch. A malformed record blocks recovery.
Once preparation starts, a hangup, termination or login monitor loss
leaves a previously active scheduler eligible for recovery, even before
it receives the pause request. Only resume or rollback can start a
replacement. Ctrl-C and an explicit scheduler stop take precedence.

The coordinator observes service activity after the task policy decision,
before arming recovery. At this point the store can preserve the verified
[macOS root identity](connector-contract.md#macos-restart-checks) for the
drain and connector, including a Gateway set up before the first task.
A foreground Gateway records Ctrl-C separately
from session loss, including while an offer awaits a decision. A private
stop marker applies to one operation, root and profile. The exiting owner
records the stop before releasing its SDK identity or while paused.
A credential reader can also own the SDK identity. Under the profile
startup lock, a Delegate connector takes an exclusive lease after SDK
acquisition and releases it before closing the SDK runtime. The upgrade
checks that lease with a shared probe, so concurrent readers cannot count
as a running connector. A busy identity without a confirmed owner remains
unresolved within the caller's deadline. The same rule covers manual
restart, managed service startup and confirmation.

A connector can observe the installation pause before the coordinator
reaches its profile. If preparation fails, the coordinator keeps startup
blocked in `restoring` until every previously active connector has released
its runtime. It reuses the profile pause check across all participating
roots without asking the scheduler to pause again. This prevents a closing
connector from confirming its own restart on the unchanged executable.
Only then can the coordinator publish `returning` and resume services.

During resume or rollback a probe can itself block the first SDK open.
If the SDK reports only contention, no runtime was returned and no live
connector is confirmed, the replacement retries outside the profile lock
within its original startup deadline. Each attempt rechecks the same
operation, selection and stop request. A live duplicate or a separate
storage fault stops the attempt.
Recovery observes SDK inactivity before checking for a stop. The paused
foreground connector carries its operation through process replacement.
Both this path and login recovery check for a stop before and after SDK
acquisition. If Ctrl-C interrupts startup, bounded cleanup rechecks the
profile and operation under the startup lock. A different live connector
prevents this write. A failed ordinary start cannot record a stop for a
replacement. An automatic start cannot clear the marker. A later explicit
start supersedes it only after acquiring the runtime. Neither path needs
the installation lock held by the coordinator.

A temporary login job names the operation and target and is removed during
completion. An optional integration refresh runs separately from service
readiness and changes only verified managed documents.

Installation handoff uses a `drain_v1` variant in that same bootstrap journal.
It owns the exact root and predecessor, stable operation identity, preparation
mode, completion authorization and candidate installed pair. Committing it
under bootstrap EX is the admission cutoff. Existing workers retain their
original records and lifetime owners; new submission and staged replay are
fenced. Saved-task reads and exact authorized cancellation have a separate,
constrained predecessor-control path. Generic startup, repair and identity
publication cannot erase the drain. Historical strict readers reject the new
variant rather than clearing it.

A manual preparation can be abandoned only on the exact eligible drain before
installation authorization. The bootstrap owner retains its abandonment
decision through cleanup and replay. This releases admission without staging
a new migration or changing task outcomes. Coordinated roots follow the
installation decision. See [operator recovery](cli-reference.md#installation-upgrades).

Before the migration journal accepts a target, the same authorized operation
may reselect a missing candidate. The guarded writer revalidates the complete
predecessor, configuration, history and both executable roles; other read or
installation faults refuse. A published migration target or completed operation
can never be retargeted by this exception.

This cutoff covers participating private admissions. External/custom producers,
including another configuration or root addressing the private endpoint, do not
hold that lease. Operator maintenance requires those writers and their in-flight
commands to be quiescent; root-wide assessment is a dated observation, not a
global writer exclusion or an OS sandbox.

For managed activation, the coordinator selects the verified target helper
before the drain. A newly published helper can still be checking readiness.
If the authenticated status reply reports only that pending check, the
coordinator polls status within the same one-minute budget for starting
the drain. It stops on a contact or cleanup error and never repeats the
begin request on the strength of a pending reply.

The supervisor still uses the previous daemon pair until the grant.
This lets one helper retain the process handle if it has to
start a stopped predecessor. During completion the coordinator can wait
up to one minute for that same migration's pending Wait. The installation
record may retain a start refusal for status reporting. Only the supervisor
can decide whether a start is allowed. If the installation cannot confirm
saving a refusal, the command reports that uncertainty alongside the refusal.

The installation staging package checks the temporary entry and its parent
before publication or cleanup. Successful rename ends ownership of the old
name, even if the directory barrier later fails. Login definitions still use
create-only publication. The selector stages symlinks in the destination
directory. These checks detect observed replacements and do not exclude
a concurrent writer outside the installation lease.

The existing migration journal owns shutdown and successor launch progress.
Its upgrade variant links to the drain, records accepted Start and the native
birth captured before reaping, and requires predecessor Wait settlement before
publication. A live custodian's actual Wait must complete. Upgrade refresh and shared
missing-helper replacement recheck accepted target Start under the same
bootstrap exclusion held through serving release; establishment follows unlock.
Native absence is a fallback only after proving no live custodian can hold that
Wait; endpoint loss alone proves neither. Even an equal installed pair requires a fresh daemon generation.
Such same-pair events remain completion history without becoming installation
lineage edges. Repeating a completed operation reads its original winner;
an uncertain Start or birth cannot authorize another launch. This adds no task
engine, executable-content identity check or per-release task-history rewrite.
If a crash leaves accepted Start without recorded birth, the handoff can remain
fenced. Preserve its records and report the uncertainty; this protocol provides
no forced reset that guesses whether a daemon launched.

Inspection journals own historical worker-exit evidence and inspection
maintenance dispositions. The journal distinguishes eligible cooperative
permission from valid tracked work awaiting canonical recovery. Validated legacy
worker observations can permit
maintenance after the originating queue is gone. An eligible current-boot
cooperative inspection can instead receive human-confirmed maintenance
permission after exact current queue mapping and positive absence of recorded
native identities. This permits neither admission nor row deletion.

Only a validated dispatched-predecessor transition in the same upgrade operation
can turn uncertain handover observation into `repeat_supervisor_ensure_owner`.
A verified maintenance-observation deadline before upgrade completion can also advise it;
supervisor maintenance owners mark only their own interrupted scans, so a
deadline from any other step, or one joined to an evidence fault, keeps
fail-closed guidance. Owners reserve part of the caller's deadline for the reply.

Taskdir can record one write-once `lifetime/closure-verified.v2.json` per eligible closed task.
It is a derived acceleration memo, never closure authority: it binds the root,
task, closure kind, reference digest, the digest of every prepared and lifetime
record the canonical proof read, and the records that must stay absent. Only
mutating maintenance owners (upgrade drain and selection, migration, inspection
migration, restart authorization) write it, after the full canonical proof and
under the same task exclusions. Passive status, predecessor status and Gateway
reads never write it. A reader takes the same exclusions, then trusts the memo
only when the lifetime inventory, every bound digest and every bound absence
still match; any
mismatch falls back to canonical proof without replacing the memo, and an
invalid or incomplete memo fails closed. Only the recording owner's proof
makes the closure's files and directories durable; status, connector status
and maintenance assessment observe the same records, check them twice for
equal bytes and issue no proof. The task store has one entry per purpose:
`ReadTaskExecutionClosureContext` observes, `ProveTaskExecutionClosureWithoutMemoContext`
proves and writes nothing for a caller that acts outside the task store, such
as the runtime quiescence check before root-context replacement, and
`ProveTaskExecutionClosureContext` proves and records the memo for a
maintenance owner. A failed proof barrier is uncertain durability and returns
no closure. The schema version is in the file
name; each version ignores other versions' memos. An unclassified lifetime
entry skips memo creation. A failed memo write removes its own stage, keeps the
proven closure and is logged as a diagnostic by the recording owner; memo
construction faults, a failed removal of that stage and an ended context remain
errors. Never-started tasks are not memoized. [Task history retention](#task-history-retention)
reuses the owned canonical proof under the same exclusions and records no memo.
Other identity, storage and observation faults still fail closed.
A named control failure crosses the owner protocol only as validated diagnostic
metadata. The owner retains the original error graph; the diagnostic grants no
retry, admission or lifecycle authority.

For an eligible same-boot cooperative task with an ended private queue row but
missing closure proof, taskdir owns one immutable `operator-disposition.json`.
It binds exact task/root/receipt/native-registration evidence and records the
human's `allow_supervisor_maintenance` permission. Preparation is stateless;
confirmation revalidates under existing bootstrap and task-owner exclusions.
Only maintenance policy consumes this permission, with fresh canonical queue
generation mapping through completed migration history. It never changes
generic lifetime closure, accepted outcomes or resource/scheduler/session/
workspace/custody/deletion eligibility. Status, collection and wait expose the
administrative stop separately; genuine native terminal evidence takes
precedence. Older readers ignore the sidecar conservatively.

The ordinary private group has no fixed task-count cap: the caller chooses
fan-out, subject to new-task pressure admission. Required provider inspections
and model discovery have their own single-slot inspection group and finite
recorded deadlines.

The queue is operational state, not task history. Maintenance removes only exact
terminal rows with validated Delegate evidence; task history is removed only by
explicit [task history retention](#task-history-retention), which never removes rows. Active, incomplete, malformed
and unrelated rows remain. External queues are never automatically cleaned.
Queue observation is streamed by record; individual control records stay bounded.

Private-task observation only requests elected maintenance when necessary;
maintenance warnings do not change the task's outcome, payload or exit code.
Overlapping callers share one queue snapshot through a derived record in the
private store. If publication fails, a successful discard lets the caller
report a diagnostic and keep its fresh snapshot. A failed discard returns
both errors.
Recovery and cleanup share their existing owners rather than a second policy.

## Execution and native lifetime

The execution runner owns one provider `Start` and its corresponding `Wait`.
The guardian owns stop authority and the native scope through finalization.
It records intent before scope creation, records the worker before acknowledging
startup, and retains its owner lease while closure is unresolved. If the started
worker's process identity cannot be observed, the guardian never acknowledges its
hello. Closure requires evidence of child exit, an unbound `Wait` record and
proof that the scope is empty. The unpublished turn then reports `interrupted`
like any other closed turn without an outcome. Earlier releases
reject that cooperative closure as an evidence fault, so keep a compatible build
for a root that holds one.

For an observed worker whose hello acknowledgement was never attempted, even
under an unlimited budget, the guardian requests an abort through the exact
child identity. It retries a failed abort while `Wait` is pending. On Linux
the guardian uses the child's original pidfd when available. Without one,
it keeps the child unreaped while an abort checks identity and signals it.
The blocking exit observation runs outside the lock so a stalled worker
can still be stopped. Once the worker is handed to `Wait`, the PID signal
path stays closed. If `waitid` is unsupported the abort is refused.

If identity observation fails, the guardian attempts to stop the child by PID
once before its sole `Wait`, while the unreaped PID cannot be reused. A reaped
child status proves exit even when the exit code is nonzero. If `Wait` fails
without a status, the guardian retains custody until the observed identity is
absent. Without that identity, `internal/lifetime/pidvacancy` must establish
that the original PID has no live occupant. A live replacement or an
inconclusive probe delays closure. These checks never signal the occupant.

A conflicting durable worker `Wait` winner is kept and reported as an invariant
fault under the lifetime commit order in the [supervision invariants](../agents/_data/delegation-invariants.md#3-supervision-deadlines-and-forbidden-signals).
Owned recovery and guardian replay, for task, workspace and inspection
lifetimes alike, first re-establish the durability of existing lifetime
evidence under the owner lease. A replay over durable lifetime evidence starts
no scope or worker. A recorded worker already decides the lifetime's single
worker, even before its `Wait` is recorded. A durably refused task launch is
terminal, but any lifetime an earlier owner prepared is resolved first. The
replay is refused as terminal only when the canonical closure resolver accepts
the complete evidence as closed; an open closure, such as a termination whose
`Wait` the earlier owner never recorded, is reconciled through owned recovery
first, a failed recovery is reported as itself, and contradictory evidence is
reported as an evidence fault. A record that grants authority, such as a launch
refusal, a session handoff witness, a user stop request, a supervisor receipt,
the private supervisor's generation, restart and scheduling records behind a
submission, an inspection migration edge or the closure behind a custody
release, scheduler release, workspace or remote capture, remote byte retirement
or legacy migration, is proven durable before that change is made, under the
[published-record reading rule](../agents/_data/delegation-invariants.md#5-durability-staging-and-filesystem-placement).
Runner startup and submission recovery use `internal/tasklifecycle/receiptmatch`
to prove an existing receipt before its numeric ID can select or reject a row.
The same attempt reuses that proof for the full row comparison. If the
receipt was absent, a matching row requires a fresh durable read before
admission. An uncertain proof withholds the row but keeps any pending command
under its original owner.

If another caller enqueues a stashed row during recovery,
`internal/supervisor/stagerace` allows a fresh observation only when the
queue reports an unknown result with no other fault. A pending command,
failed receipt callback or failed lease release stops that attempt.
Inspection polling can retry a completed transient status command within
its original deadline. A separate read or close failure stops the retry.

Reports of current state, such as `status`, `collect`, continuation and recheck
offers, maintenance assessment and workspace or checkpoint descriptions, read
the same records without proving them, through journal handles that refuse to
write. A successor inspection journal records `chain-proven-v1.json` once every
migration edge behind it and its own request are proven; a matching record lets
later opens skip that proof, a journal without one is proven on its next acting
open, and older binaries ignore the file. Reopening an existing lock syncs
nothing; only creating one does. A user stop the guardian cannot prove durable terminates nothing: the
work stays supervised under its deadline and the next poll repeats the
proof.
The worker, `Wait`, launch and termination writes, which the guardian retries
until durable, report a failed stage removal as `task.ErrStageCleanup` on the
private diagnostic line even when a retry finds the record durable, and the
lifetime result is unchanged. Other writes return that cause with their result.
Every lifetime reader ignores the orphaned stage file.

Passive observation (`status`, `collect`, continuation offers) never takes the
runner's `.run.lock` before the runner has acquired it (`provider.start`,
`provider.exit` or an outcome exists) or durable evidence shows no runner can
still start: a terminated deadline stop (budget or output silence) or a
validated lifetime closure. A probe that collided
with the runner's single nonblocking start acquisition would end the turn.

Cancellation first records a durable request. The live guardian observes it and
uses the same finalizer as budget expiry and recovery. A direct supervisor stop
requires fencing provider startup under the lifetime-owner lease. A queue-row
end or shutdown acknowledgement alone does not prove native closure.

Linux uses a delegated cgroup v2 when available. Otherwise Linux and macOS use
cooperative private sessions with platform-specific process identities. The live
owner tracks descendants; ownerless cooperative recovery cannot simply assume
the scope is empty. Native portability claims require native-host checks.

The immutable task request owns a finite or unlimited execution budget.
`budget_nanos` is derived, with zero reserved for explicit unlimited execution.
Unlimited tasks do not arm wall-expiry timers. Control RPCs retain a ten-second
bound; a separate thirty-second startup deadline covers preparation through
worker hello and is removed from idle execution after the handshake.
Native inspection commands keep the selected task budget. Projection network
reads under unlimited execution use the existing finite auxiliary inspection
bound. Finite provider work retains its immutable deadline. Already-started stop/finalization
uses a separate bounded cleanup phase; it cannot renew the provider budget.
Each durable transition is recovered by its existing owner after interruption.

## Installed provider execution

Adapters launch the installed tool directly using argument arrays and a canonical
working directory. Native permissions and settings remain effective. Read-only
selects a provider's native mechanism; it is not an independent Delegate sandbox.

Ordinary brief transport closes after the finite input. Machine-protocol adapters
use a core-owned channel even without user interaction; explicit clarification
and steering remain separate advertised capabilities.

Required help/entrypoint checks establish the observable launch capability;
native protocol and completion checks establish the result contract. Compatible
provider updates are accepted through behavior checks. Optional reported release
numbers are diagnostics, not admission criteria.

The [product boundary](../agents/_data/product-boundary.md) owns provider-installation
policy; the [adapter contract](../agents/_data/adapter-contract.md) owns launch and
interpretation requirements. Older admitted tasks retain their recorded contracts.

## Evidence and publication

Task files remain authoritative. A validated `outcome.json` is the terminal
winner; `result.txt`, raw streams and declared artifacts are evidence referenced
by validated descriptors. A queue result, provider exit or stop request cannot
stand in for that outcome. Committed evidence can be collected without a live
provider or supervisor.

Preparation rereads and validates the recorded request, metadata and brief.
Execution independently validates the exact brief descriptor it supplies.
Large brief validation streams bytes rather than retaining extra full copies.
Raw writers must finish before sealing and publication.

### Native output and derived recovery

Adapters consume bounded views of native records and stream accepted answer text
into core-owned staging. Unused metadata is skipped; consumed identity and
completion fields remain validated. Optional accounting is separate from success.

Saved interpretation revisions remain available for reproducible collection.
Explicit offline recheck reads the original sealed input and publishes a derived
answer/report separately. It does not relaunch the provider, replace the original
outcome, or change continuation authority. See
[offline recovery](../skills/agent-integration/references/result-handling.md#offline-recovery).

## One turn and continuation

A task has one immutable request and at most one provider launch attempt.
Continuation creates a separate task linked to one predecessor and its exact
native session. The session reservation must be released through validated
terminal or canonical lifetime-closure evidence; a queue end or timestamp alone
does not authorize another launch. Sealed predecessors are collected first.

A closed, unsealed turn can report interruption without inventing provider
success. Cancellation and explicit stop guidance take precedence over automatic
continuation. The successor uses its caller's context, preserves the required
recorded compatibility, and never silently selects a fresh session. Adapter-owned
successor rules may advance eligible historical contracts; predecessor records
remain unchanged. Native Codex review does not support continuation.

A predecessor therefore never records who continued it. Local `status` and
`collect` derive that view: TaskDir lists the claimants of the one conversation
without a lock, and `internal/tasklifecycle/observe/successors` accepts a claimant
only when its own immutable request names the observed task.

Exact eligibility and caller actions belong to the
[continuation reference](../skills/agent-integration/references/continuation.md).

## Fresh admission resource check

Only new dispatches and continuations check host resource pressure. Resource
observations belong to that invocation, not a background controller or shared
capacity reservation. The lifecycle owns the admission decision.

`resourceadmission.GuardPolicy` owns invocation-local CPU/memory selection; its
zero value enables both guards. Dispatch and continue parse independent default-on
flags. Assessments retain that immutable policy, derive `disabled_guards`, and
can be reused only for the same policy, execution scope and freshness window.
Disabled guards have no findings or dedicated host reads; shared target-cgroup
reads remain available to enabled guards. With both disabled, neither checking
nor scope refresh resolves a target or waits for samples. `clear` describes
enabled guards only. Selection is not persisted, forwarded to the provider or
inherited by nested tasks or scheduled work. The flags are accepted only by
dispatch and continue.

For remote overrides, the coordinator verifies the destination's
`resource-guard-override` capability before snapshot upload and send intent.
The verified invocation-local result is bound to destination identity and policy;
it grants no admission authority. Policy travels only on Admit, outside saved
intent. Existing-only reconciliation strips it and cannot launch new work.

The policy distinguishes sustained CPU/memory pressure from transient readings.
Confirmed critical pressure can refuse immediately; an unavailable metric adds
a warning instead of refusing by itself. Confirmed pressure on another independent
metric can still refuse. Linux target-cgroup observations supplement host
observations where available; hidden ancestors and unsupported measurements limit
what can be established.

Confirmed host CPU refusals may include optional JSON evidence under
`resource_admission.diagnostics.host_cpu`: the native counter unit (`ticks` on
Linux, `seconds` elsewhere), busy threshold, required streak and at most three
consumed intervals. Each interval gives elapsed milliseconds, finite counter
deltas and a valid busy fraction when available, plus its classification and
a stable reason when unavailable. This evidence uses the same samples and
decision as admission; it adds no reads or policy. It carries no absolute times,
paths, process IDs, environment values or raw errors. Other resource outcomes
and human output are unchanged.

A refused fresh admission creates no ordinary task record. That storage fact
does not always produce `task_record: not_created`: an explicit-ID request can
retain `task_record: unknown` with `stop_and_report`. Preserve the actual public
response rather than inferring absence or retry permission from the refusal.
Running tasks, status, collect, cancel and existing recovery are untouched. No
work is paused or offloaded; admission cannot guarantee that an accepted task
avoids a later OOM.
See [resource response handling](../skills/agent-integration/references/result-handling.md)
for the caller's bounded retry or stop decision.

## Runtime discovery

Provider registration is static; runtime compatibility comes from required native
behavior. Providers, capabilities and advisory model discovery expose distinct
facts. Listing a model does not prove account access or successful execution.

Model discovery runs a bounded native inspection without admitting a provider
turn. Enumeration completeness and known effort metadata remain separate.
Negotiated machine-protocol versions and Delegate's recorded interpretation
revisions serve different purposes from a provider's optional release diagnostic.
See [discovery and model selection](../skills/agent-integration/references/command-reference.md).

## Scheduler storage

The
[schedule commands](../skills/agent-integration/references/command-reference.md#schedules)
manage definitions without launching providers. The separate foreground
[scheduler runtime](../skills/agent-integration/references/command-reference.md#scheduler-runtime)
drives due work under one execution owner per root.
Its application loop composes short claims, bounded admission and reconciliation
through consumer-owned ports. Task records remain execution/closure authority;
the database stores occurrence identity, reservations and cached observations.
Recurrence calculation is isolated in `internal/scheduler/recurrence`.
The command owner validates captured creation inputs through `BuildDefinition`;
`PlanStateChange` and `ApplyStateChange` own mutation decisions, while `Create`
preserves exact-definition readback after an uncertain write. The application
captures CLI/I/O inputs and checks public response encoding before mutation.
Create and serve share `scheduler.OpenOrInitialize`; passive reads do not
initialize absent storage. Provider preparation stays in the existing execution
path. Ordinary dispatch, status and collect do not depend on the scheduler
database.

### User-started scheduler host

The foreground host implements the ownership below. Implementation presence
does not establish native or real-provider acceptance for a particular build
or platform; those require the explicit checks described below.

The user starts `delegate scheduler serve` in an independent terminal or tmux
pane. Explicit startup initializes absent storage before normal host ownership;
an empty calendar can become ready and accept later definitions from other
projects without a restart. The foreground host owns one exclusive host lease H per
canonical root, its desired-state writes, generation/attempt identity, child
channel, Start/Wait and restart timing. The scheduler child owns execution lease
E throughout joined runtime shutdown. During host/runtime arbitration acquire H
before E; the temporary initialization E lease closes before acquiring H.
Compatibility
`scheduler run` uses the same arbitration and runs without automatic restart.

It announces its own foreground generation under H before acquiring E. Passive
status reports `foreground`; an older managed-host stop receipt cannot mask the
current invocation. Its joined-finish receipt is distinct from managed stop
acceptance. Public stop does not terminate it and instead returns
`stop_accepted: false` with `next_action: stop_foreground_runtime`; the user ends
the raw invocation in its original pane with Ctrl-C. Managed `serve` is preferred.

SQLite remains the sole durable calendar authority. The host does not keep a
second schedule list, create a Pueue infrastructure row, or gain provider retry
authority; admitted tasks keep their existing Pueue and guardian owners.

The host retains the user's launch context in memory and passes it explicitly
to each child, without persisting a full environment. The child uses an
independent session and an owned pollable control/readiness channel. Exact
root/generation/attempt and live host confirmation fence readiness and the first
scan. One successful Start owns one Wait; a readiness timeout, busy E or missing
heartbeat cannot authorize a replacement. A settled unexpected child exit or a
definitively failed Start that created no child can enter the host's
[restart policy](../skills/agent-integration/references/command-reference.md#scheduler-runtime).
Application composition supplies the child's before-Ready callback, which reads
and validates every current saved definition before readiness or the first scan.
An incompatible definition reports degraded state and disables automatic child
restart for that incompatibility, preserving definitions rather than retrying
the same unreadable input indefinitely.

Create/resume preserve the saved definition and ID, then check a compatible live
host. An absent host produces exit `3`, `schedule.saved: true`,
`scheduler.next_action: start_required` and exact `scheduler.serve_command` argv.
Application composition owns this response projection; JSON and human output
preserve argument boundaries. The [response contract](../skills/agent-integration/references/result-handling.md#schedule-definition-and-host-results)
keeps host readiness and optional stop acceptance separate from saved definitions
and completed shutdown. Pure transport unreachability after saving is pending
exit `3` without a top-level error; an owner-derived permanent
`scheduler.fault: true` yields exit `1` while preserving `schedule.saved` and its
ID. The host owns that fault decision; CLI projections do not infer it from
diagnostic strings or degraded state. These commands do not start a detached
host or reset an existing cooldown. Passive `scheduler status` observes the host
without spawning, migrating, repairing or cleaning anything. A separate
health action preserves the legacy status/stop wire contract. The host owns one
metadata probe of its original selected Delegate/runner and derives installation
readiness without changing its lifecycle fault/retry authority. Public
`host_ready` retains the lifecycle fact; `ready` also requires available health.
Unknown health never proves readiness, and executable contents are never read.

Stop durably fences stopped intent and ends admission. H remains held and the
host keeps authenticated status/stop responsive while joining its child and
waiting for any predecessor that still holds E. After E is free, the H owner
acquires E and publishes a closure witness bound to the exact stopped intent.
It then finishes accepted controls and releases E before H. Completed stop
requires the validated witness and exact host absence; host death before the
witness remains accepted but pending, as does a fence readback that its context
interrupted: that read proves neither absence nor a fault. A validated authenticated acceptance
survives a later readback error, alongside that error. Timeout is not completed
shutdown. The host also joins its single metadata probe while servicing
controls. A blocked kernel filesystem call can retain H indefinitely; the
observation timeout does not cancel that I/O or authorize early lease release.
Independent tasks keep their owners.

Child crashes can recover while the host lives. Loss of the host/pane or reboot
requires a new explicit user start. The lifetime guard recognizes an explicit
Delegate task-scope marker and native Linux Delegate cgroup membership. It does
not reconstruct guardian ownership or historical ancestry, and cannot detect
every enclosing ancestor. Missing positives or a successful check do not attest
independent placement; the independent user-start contract remains explicit.
There is no OS service
installation, automatic detached bootstrap, new daemon dependency or negative
ancestry proof. Native
Linux/macOS candidate runs must verify this composed path. The acceptance driver
defaults to `managed-host` and keeps `service` as an optional legacy mode; adding
that mode does not establish completed native or real-provider verification.

### Calendar storage and evidence

History reads occurrence rows and compact skipped intervals from that same
store. Each occurrence keeps at most its last cached observation, explicitly
dated; it is not a second task lifecycle or a journal of every status poll.
Execution detail joins the occurrence with validated local task records through
a passive, rooted reader. Neither query calls task recovery, probes filesystem
capabilities or changes the cache. Task files remain authoritative even when a
historic cache is stale or its referenced files are unavailable.

At proven native closure, the application adapter can finish sealed-result
publication through the existing collection owner before recording its final
observation. Release and publication remain separate facts. A never-launched
disposition needs the existing permanent refusal plus complete lifecycle proof;
a missing queue row or elapsed time is not enough. See
[scheduled result handling](../skills/agent-integration/references/result-handling.md#scheduled-execution-results)
for inspection and same-task recovery decisions.

The scheduler owner lease alone may initialize or migrate
`<root>/.scheduler/schedules.sqlite`. Opening does not initialize or migrate it.
Application composition gives `schedule create` and explicit user-started
`scheduler serve` the same absent-storage initializer. It rechecks confirmed
absence under the scheduler owner lease and uses that owner's migration API.
The temporary scheduler handle and initialization lease close before normal
host startup; the base store remains open throughout `host.Serve`.
An initializer that loses the nonblocking lease reports busy without starting a
host/child or persisting a definition; the base root and lock file may already
exist. A caller can rerun after the competing initializer finishes.
Existing root metadata is preserved. Passive reads only open existing storage;
list can report absent storage as empty. Compatibility `scheduler run` requires
existing storage. Neither path initializes it.
The database and directory must be private, user-owned and not symlinks.
Task files and artifacts are preserved. Bounded passive reconciliation derives
health from existing evidence; it never repairs or rewrites task history.

Schema v2 retains root metadata, schedules, occurrences and skip spans in strict
tables, with immutable admission-attempt/hook records and separate derived
results, notification claims, quota policy and active holds. Transactions verify schema/root identity and required SQLite settings.
One unreleased occurrence per schedule is database-enforced. Short immediate
transactions use a reserved connection; uncertain commits require readback.
Only a newly committed claim authorizes its invocation, not a rediscovered row.
Startup after downtime skips past appointments in compact spans; host/child
recovery never builds a catch-up queue or redispatches an uncertain task.

The adapter requires rollback `DELETE`, foreign keys, `synchronous=EXTRA` and
its busy timeout, with `fullfsync` on macOS. It refuses incompatible schemas or
modes rather than converting them. Durability remains SQLite's documented
semantics; a database transaction alone cannot promise exactly-once external
execution. The scheduler's contract and sealed adapter retain this boundary.
Existing compatible schema/data are reopened unchanged. Unsupported or corrupt
schemas fail explicitly; inspection does not repair them. Scheduler storage does
not migrate ordinary task JSON, results or logs into SQLite.

### Reliability ownership

The dispatch worker saves typed admission-attempt diagnostics before result
delivery, even when cleanup or observation fails. Attempt facts cannot release
a reservation. A separate passive evidence port feeds paged health reconciliation,
including late publication after release. The durable result ledger owns only a
derived projection: outcomes remain task-owned. A task-local evidence fault
retains that reservation while other schedules continue; root identity, storage
and unresolved cleanup faults remain fatal. Unknown later gaps block asserted
failure streaks and defer quota decisions. The reconciliation worker has its own
bounded mailbox; shutdown joins never depend on an undrained admission channel.

Immutable hook configuration is a child of the schedule header and its digest,
not the provider request. Durable notification claims precede one bounded native
callback attempt. Its regular-file stdin and null output use the existing
isolated command owner. Callback faults cannot change occurrence results.

Quota policy is mutable operational state. Claims check holds transactionally;
a monotonic source floor excludes earlier work on enable/resume and prevents
late advice from reinstalling or extending consumed holds. Held appointments
become compact skips without catch-up. Existing positive policies do not alter
already admitted tasks.

The existing runner budget owner also arbitrates optional output silence from
monotonic positive capture reads. The interaction engine tells it when a question
opens or the last one closes, and the limit is paused in between; the wall budget
is not. Guardian termination, stop receipts and
continuation use the same cause-aware lifecycle path. Native Wait disarms the
silence and blocked-provider limits before stream joins, unless one already
elapsed; wall-budget cleanup remains enforced.
Status timestamps are approximate capture metadata, not another timeout owner.

## Task history retention

`delegate tasks prune` is the only transaction that removes task history; no
upgrade or observation path initiates retirement. Opt-in automatic
retention runs that same
transaction in-process, as described below. `internal/retention`
decides eligibility as a pure function over facts gathered by their owners:
taskdir supplies closure, publication, session-release, namespace and binding
facts; the application supplies the private queue snapshot, legacy custody,
scheduler occurrence and workspace-registration facts through a consumer-owned
`RetirementGuard`. Every unknown or unobservable fact refuses. Preview takes
only existing exclusions and writes nothing.

Before inventory, `prunecommand` opens existing metadata, checks the host's
physical root for automatic runs and requests `taskdir`'s nonblocking exclusive
`.retention.lock` for either apply mode. Only the winner probes the filesystem
and can start automatic retirement. The lease outlives every batch, reclamation
and store cleanup. A loser cannot queue a second pass. This exclusion requires
cooperating writers. Preview stays passive.

`internal/taskdir` owns the transaction. Under each batch's root bootstrap EX,
when the root has one, it takes maintenance SH, the conversation's session EX
(claimants only), namespace-mutation SH, per-ID namespace EX, then admission,
lifetime and run EX, re-proves eligibility with the owned closure proof, and
commits a create-once retirement record at `.retention/ids/<task_id>.json`
through the normal durability algorithm. The record binds the root, task, request and metadata
digests, closure kind and reference digest, publication and outcome evidence digest,
a digest binding any validated session release (provider, conversation and
release evidence), closure and retirement times, and the task and `tasks/`
directory inodes. Device numbers are not recorded, because they can change
after a restart; each check requires the inode to match on the filesystem
currently holding `tasks/` or the trash; it holds no brief, workspace path or provider output and is never outcome
authority. The task directory is then renamed into `.retention/trash/<task_id>`
on the same filesystem and both parents are barriered. Reclamation runs after
the batches, in sorted batches with the same count and time bounds, each under the bootstrap EX:
it removes a trash entry only under its per-ID namespace lease, with a valid
record whose identity matches the entry.

Every apply batch, retirement or reclamation, first reads the private
supervisor transition records under that bootstrap EX through
`pueue.PrivateRuntimeTransitionPending`: the migration journal, the bootstrap
record (drain, runtime restart or legacy intent) and the identity publication.
Their writers hold the same lease, so each batch runs wholly before or after a
transition. A pending transition stops mutation with `runtime_transition_pending`
and `rerun_prune`; an unreadable record is `runtime_transition_unobserved`,
never clear. A root without a bootstrap lock keeps the lease-free manual path,
where no queue snapshot exists and nothing is eligible.

The scheduler host owns automatic retention. Under its exclusive host lease,
`internal/scheduler/host/internal/maintenance` binds a versioned, root-checked
`scheduler-host/retention.json` checkpoint to the host epoch. It resolves the
explicit saved policy and separate temporary progress. Only a validated handoff
can restore the same session. A legacy age does not create a saved policy.
The host publishes via the task store's control transaction. Only it may replace
that checkpoint, as only `internal/alerts/setting` may replace the alert setting
(`ownership/journal`). The host records an automatic start before mutation, then
records the result after the run.
An unconfirmed finish prevents automatic replay of that saved start.
A preflight skip uses a nonblocking observation write. An unconfirmed
observation pauses the host without assigning a new deadline.

The host event loop derives the next due time from the confirmed finish,
coalesces missed runs and joins active cleanup before releasing its lease.
On a managed handoff, the outgoing host waits for the child and cleanup
worker to exit. Before it reports `paused`, it records the join or the
session's pause reason in the same checkpoint when needed. A transfer
failure blocks the pause before task drain. Only a verified return to the
same host and installation can restart its child in place. The host keeps
automatic cleanup paused and never repeats an uncertain write. The replacement
checks the prior epoch and operation and consumes a successful join once.
Missing proof pauses automatic cleanup even if a previous run has a known
finish time. An unfinished start or recorded fault already prevents replay.
An ordinary new session ignores the handoff field and uses the selected
policy's own progress.

An authenticated versioned status query supplies source and action. Only
explicit rejection of the new request allows fallback to the older report.
The query cannot change policy. See [automatic retention](cli-reference.md#automatic-retention)
for timing, faults and recovery.

Only another `tasks prune --apply`, manual or automatic, resumes: a record with an intact matching
source directory finishes the rename, and a record with a trash entry finishes
removal. A changed identity, a source and trash entry together, a trash entry
without a valid record, or an unrecognized entry is preserved and reported.

The record is a permanent ID fence. Task creation and launch permission check
it under their admission exclusion, so a retired ID is never admitted or
launched again. Readers classify an absent task as `task_pruned` only when a
valid record for that root and ID exists. An absent task whose record cannot
be read or validated is an evidence fault; every other absence or read error
keeps its existing classification. A continuation whose predecessor is retired
after admission but before its prospective inspection worker reads it is
refused by that worker. The worker writes a create-once `refusal.json`
(`predecessor-pruned`) before the ordinary `unavailable` result and completion,
in the same journal transaction. Admission reports `predecessor_pruned` only
when that refusal accompanies the validated completed pair and the store still
proves the retirement. Any other inspection failure, including a native failure
followed by retirement, keeps its inspection classification. The result
vocabulary and worker exit proof are unchanged. Maintenance, history and inventory scans
skip retired IDs. A session release whose claimant was retired remains valid
only when the record's binding digest matches that exact release; the record grants no
new release or handoff. The first apply that proves a task eligible activates
the required root feature `task-retention-v1` under exclusive maintenance; older
binaries then refuse the root instead of treating a retired ID as never created.
See the [operator reference](cli-reference.md#task-history-retention).

## Failure and recovery

Admission, liveness and publication are separate observations. Recovery rereads
durable evidence and preserves a terminal winner. Ambiguous submission or creation
never authorizes replay merely because a task ID or process is absent.

Response guidance distinguishes request correction, existing-task observation,
bounded resource retry, workspace observation, supervisor migration and stop/report.
The [canonical response procedure](../skills/agent-integration/references/result-handling.md)
owns their precedence. Migration preserves the original command intent: a failed
continuation cannot become a fresh dispatch. Optional maintenance is not permission
to repair provider settings or substitute another provider.

## Structured interaction within a turn

Explicit interaction uses a core-owned bounded stdio channel. Adapters translate
native messages; they do not own process control or terminal sessions.
The runner journals questions, while reply/steer commands append messages under
the journal's lock. Delivery is reserved durably before writing a native frame;
uncertain delivery is not automatically replayed. An adapter may use another native
mode for this channel: Pi runs its RPC mode for interactive tasks and its JSON mode
for ordinary ones. The
[adapter contract](../agents/_data/adapter-contract.md#native-interaction) owns each
provider's rules and the [limit on a blocked provider](../agents/_data/adapter-contract.md#blocked-provider).

The runner's `ready` event records `interaction_version`. Writers add an author or
option values only from version 2, and optional questions, choice limits and
refusals only from version 3, because journals are decoded strictly and an earlier
runner would reject the new field. A remote destination declares the same support as
`interaction-version-2` and `interaction-version-3` in its `Hello`.

A reply is checked against its question before it is saved, so a wrong answer is
refused and the question stays open. When the turn ends, the runner first stops
accepting messages, then closes input, waits for the writer's last receipts and only
then records `closed`. For a provider that never confirms an answer, the protocol
resolves the question when the answer is written.

One pure function ends an interaction, whether the journal has a `closed` event or
only stop, deadline or outcome records prove the end. It moves pending requests to
`unanswered_requests`, which is derived and never saved. Every accepted write
leaves room for that ended state and for bounded delivery reasons, so closing
cannot fail for size.

Native completion closes input. The closed interaction journal is sealed with
the streams, while the guardian retains cancellation and the original budget
policy. Unlimited interaction has no wall deadline.
Delivery acknowledgement is not task success. A later conversational turn still
uses a separate linked task. See the
[interaction reference](../skills/agent-integration/references/interaction.md).

Claude can start native turns of its own for guidance, so its first result does not
end the task. `internal/provider/claude/stream` alone decides when it is over, with one
reducer for the live task and for replay: every answer, background agent and question
is settled, no turn is queued and the session reports idle. Guidance written at that
moment could still be on its way. Delegate therefore asks Claude one small question
after the last guidance and closes input when it is answered, because Claude answers
in order. It never waits for proof that a message was read.

### Task state

`internal/tasklifecycle/observe/activity` owns the one-word task state. `Read`
collects the facts from task records through a passive reader, and the pure
`Resolve` picks the state. `status` and the terminal workbench both call `Read`,
so they cannot disagree about the same records. The state is derived on every
read and is never saved, also not in the workbench's history database. It reads
output metadata only.

`internal/tasklifecycle/observe/workingdetail` adds what a working task does. It
converts the whole lines in the last 64 KiB of stdout, so its cost does not grow with
the output. `status`, the workbench and `attach` all use it. While a task is still
starting it shows only the newest warning, such as a declined extension question.

### Watching a task

`internal/attach` polls saved records; there is no daemon, socket or subscription,
and a task does not know that it is watched.

| State | Owner | Writers | Readers |
| --- | --- | --- | --- |
| Interaction journal and captured output | `internal/taskdir` | The task's runner; a reply or steer adds its message to the journal | `InteractionFollower` and `CapturedFile`, which hand out only new events and notice a replaced or shortened file |
| Position of one watch, the cursor | `internal/attach/cursor` | That watch | The caller, who passes it back |
| Whether the task is over | `internal/attach/ending`, from the task state | None; derived | That watch |
| What a person sees of the task | `internal/attach/conversation` | The records of that watch | `internal/tui/conversation` |
| What one screen holds unsent: text, and a message or new task whose save is unclear | `internal/tui/conversation/internal/draft`, `outbox` and `succession`, in memory | The person | That screen, which repeats only the same message or the same start |
| The kept copy of it, `unsent-<n>.json` | The one window that holds `.unsent-<n>.lock` | That window, through `internal/tui/conversation/internal/keeping`. `internal/taskdir` hands out the slots and `internal/task/unsent` defines what is in them | That window, and after its end the next one that opens the task |

Unsent text belongs to the window in which it was written. Several windows can be open
for one task, and each has its own slot: a number with a lock and a file. Nothing is
shared between them, so nothing has to be merged. A window takes an empty slot with its
first text and holds the lock until everything in the slot is sent or deleted, or until
its process ends. The kernel releases the lock then, also after a crash. Lock files stay,
so the slots have the numbers from 1 on without a gap.

A window that opens a task and holds nothing for it looks for a slot that is free and not
empty. It takes the whole text over, an unclear message or start before drafts, and says
if there is more. This look creates and changes nothing. A file that cannot be read is
named and stays, and its slot is not used.

The window in memory decides, and the file follows one second after a change and on
leaving. A message or a start is in the file with its final ID before it is sent or
started. If it cannot be kept, nothing is sent. The same operation keeps its own end as
its last step, which also works after the screen has closed: the text is then gone, is a
draft again if it was refused, or stays with its ID while the outcome is unclear. So after
a crash the next window repeats the same message or the same start instead of making a
second one. A save that failed leaves either the old or the new text, and the next one
makes up for it before anything else is sent. The new file of a save has a fixed
name for each slot, so what a crash left of it goes with the next save.

Messages from several windows need no order among the windows. The interaction lock of
the task saves each ID once, and a second start in the same session is refused as long as
the session is in use. The file is private, never part of the evidence, goes with its last
text and goes with the task when that is pruned.

With `--input`, one loop does everything. Its pause between two looks at the records
is a bounded wait for a line; a line is saved, answered with a `submission` record and
the loop goes on. So the cursor, the input and the output have one owner and need no
lock. While a message waits for a lock of the task, only this watch waits. The message
rules stay in `internal/task/interaction` and `internal/taskdir`; attach adds none.

Events and output live in different files. So each event saves, under the interaction
lock, how much stdout was captured before it (`stdout_bytes`, journal version 4). In
each look attach measures the output, checks without waiting that nobody is saving an
event, reads the journal, and only then sends output up to the measured size. An event
saved later has a position at or after that size, so a live watch and a later one give
the same order. While an event is being saved the output waits for it, without a limit:
a dead writer frees the lock, and the runner fails its task if it cannot get the lock
for five seconds. The number only orders: a missing one, or one beyond the captured output, leaves the place
unknown. A negative one, or one in a journal of an earlier version, is invalid evidence.

A reply can name the event that asked its question. `internal/task/interaction/askedquestion`
refuses it under the same lock when that question is no longer the open one. The screen
always names it; for programs it is optional.

A result can be published while the runner still holds the task. Attach sends the
end when the result is published, or when the runner has let go, no message is still
being saved, and a second look at the records gives the same answer. Until then it
keeps watching, because either could still write. It reports an evidence error
instead of an end when records are missing that the others prove. A task that is
proven closed accepts no new message.

Whether a message can still be delivered has its own lock, `.inbox.lock` in the task
folder. The runner of an interactive task holds it from before the first message can
be saved until it can deliver no more, and a crash frees it. Everyone else only
shares it for a moment, once the provider is ready. So a busy lock means that the
runner still delivers messages, and a free one means that nobody will. The run lock
cannot say this: publication, maintenance and settlement checks hold it exclusively
too.

A runner of an older release holds no such lock. For its tasks a free run lock or
proven closure ends the messages. If such a runner and its guardian died before they
recorded the end, a message sent at the moment of a maintenance check can still be
called `queued`; a later look shows that the interaction is closed.

Display output never decides a result. The architecture guard lets only provider
registrations, the display packages, `internal/attach` and `workingdetail` import
display code.

### Question alerts

| State | Owner | Writers | Readers |
| --- | --- | --- | --- |
| The person's choice, `alerts/setting.json` in the state root | `internal/alerts/setting` | `delegate alerts set` | `delegate alerts show`, each interactive task's runner once |
| What happened to a task's alerts, `alerts/` in the task folder | `internal/taskdir`, with the record rules in `internal/task/alertrecord` | That task's runner | `status` |

The runner freezes the choice in `alerts/session.json` when the provider starts.
After a question is in the interaction journal, `internal/alerts/delivery`
claims each alert, sends it and records the result. Every file is created once,
so an existing claim forbids another send, and a claim without a result shows as
`may_not_have_arrived` once the runner is gone. The desktop and the person's
command have separate lanes, so one cannot delay the other, and the protocol
engine only appends to memory. All sending ends before the guardian proves the
runner's process scope empty. Alert faults go to the runner's log and never into
the task result.

`internal/alerts/notice` builds the words and the command input from identities,
the provider and the deadline; it refuses an identity that is not Delegate's own
format. `internal/alerts/desktop` uses the session bus on Linux and `osascript`
on macOS, with the words as arguments and never as script. `internal/callback`
runs both the person's alert command and schedule failure hooks, so their limits
stay the same. `internal/desktopbus` connects to the session bus for alerts and
for the Gateway sign-in browser.
