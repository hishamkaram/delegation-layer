# Adapter Contract and Runtime Capability Checks

This document defines the normative requirements for provider adapters
(`antigravity:print`, `codex:exec`, `codex:review`, `claude:print`,
`ccr:print`, `pi:json`, and `opencode:run`).

## 1. Supported Runtime Profiles

| Adapter | Capability Profile | Approval Policy | Command Shape & Flags | Deferred Capabilities |
|---|---|---|---|---|
| `antigravity:print` | `read-only`, `workspace-write` | native `plan` for read-only; native automatic approval (`always-proceed`) for writes | read-only: `agy --sandbox --mode plan --add-dir <canonical-workspace> ...`; write: `agy --sandbox --mode accept-edits --dangerously-skip-permissions --add-dir <canonical-workspace> ...`; interactive: `agy acp --sandbox --add-dir <canonical-workspace>`, plus the same bypass for writes, with the mode set in the session | extra writable roots |
| `codex:exec` | `read-only`, `workspace-write`, `unrestricted` | requested native sandbox/full-access contract | `codex exec ... --sandbox read-only|workspace-write|danger-full-access ...` | ephemeral sessions |
| `codex:review` | `read-only` | native review operation in the read-only sandbox | `codex exec -c sandbox_mode="read-only" ... review --uncommitted|--base <branch>|--commit <sha>` | no continuation or workspace-write |
| `claude:print` | `read-only`, `workspace-write` | native `plan` for read-only; `bypassPermissions` for unattended writes | `claude --print ... --permission-mode <mode> ...`; interactive tasks add Claude's stream-json host protocol without its plan approval tools | independent containment |
| `ccr:print` | `read-only`, `workspace-write` | Claude native `plan` for read-only; `bypassPermissions` for unattended writes | `ccr launch --model <alias> --auth-mode provider-only --print --permission-mode <mode> -- ...`; interactive tasks add Claude's stream-json host protocol after `--` | subscription pools, independent containment |
| `pi:json` | `read-only`, `workspace-write` | read-only uses read,grep,find,ls with extensions disabled; workspace-write uses Pi's built-in read,bash,edit,write tools and provider-native approval | `pi --mode json ...`, or `pi --mode rpc ...` for an interactive task; read-only adds `--tools read,grep,find,ls --no-extensions`; workspace-write adds `--tools read,bash,edit,write` | independent containment |
| `opencode:run` | `read-only`, `workspace-write` | native ACP `plan`/`build` mode; native permission requests answered `reject_once` for read-only and `allow_once` for workspace-write | `opencode acp` started in the workspace directory; mode, model, and effort are acknowledged `session/set_config_option` values | independent containment |

Native owns permission intent/default resolution. Gateway-v2 omission selects
`unrestricted`; explicit supported modes, historical requests and continuations
retain their recorded meaning. The local CLI default remains `read-only`.
Unsupported modes refuse with `unsupported_permission` before provider preparation
or launch; no provider substitution or narrower-mode fallback is implicit.
Claude/CCR permission bypass alone is not proof of disabled sandboxing, so their
current profiles do not advertise unrestricted. Per-mode interactive and byte-cwd
capabilities remain explicit; fixtures/argv checks do not prove installed-provider
execution or containment. See [the connector contract](../../docs/connector-contract.md#device-paths-and-native-permission-defaults).

Each native adapter locates its executable during static preparation and records
the resolved path in the immutable candidate. The
[product boundary](product-boundary.md) owns installed-tool observation and
compatibility policy. Lookup uses the
unfiltered preparation scope that composition supplies to the factory, which
may be a recorded scope that composition selected. An adapter does not replace
that scope with a recorded launch environment; a recorded environment only
selects the launch environment, under the provider's own saved and unrecorded
rules. Managed runtime-only
admission records the required capability digest with no observed version.
The task's already-supervised runner verifies that the file is still executable, runs its
help command, and checks the stable public entrypoint flags that
the profile can observe reliably before finalization and provider launch.
No standalone version command is run.
Native policy projections, custom runners, and historical contracts retain
their required admission inspection. A
provider's complete launch argv remains subject to the provider process and its
result predicate; rapidly changing or pipe-truncated forwarded options are not
turned into a stale admission allowlist.
Documented SDK protocol options that are absent from public help (Claude
`--permission-prompt-tool stdio`) additionally require protocol fixtures and
live handshake acceptance; public help alone does not prove native interaction. A
reported version is an optional diagnostic. The current runtime probe records
only the resolved executable path and leaves optional installation diagnostics
empty; it does not extract version text from help or protocol output. Historical
populated diagnostics remain subject to their recorded-field validation. A
fresh launch may refresh the provider runtime path after the current capability
probe. Provider compatibility is decided from observed behavior (help output,
declared flags, and the adapter's protocol and result checks). Delegate's own
contracts remain real checks: profile, predicate, and protocol revisions, and
the worker, supervisor, and native-helper identities. The
[product boundary](product-boundary.md) owns the rule that provider
installations are mutable and user-owned.

## 2. Launch Planning and Preflight Policy
- **Native Configuration**: Provider CLIs own configuration, authentication,
  MCP servers, hooks, plugins, skills, and native policy. New admission does not
  rewrite these sources. A provider-specific permission contract may inspect
  documented startup state and pass native controls required to make the
  requested mode effective; those controls are capability-probed and recorded
  with the launch plan. Permission modes select native behavior; they do not
  establish independent containment.
  Workspace-write requests unattended execution, including native automatic
  approval where available. Native access may extend beyond the workspace;
  remaining provider restrictions are reported, not repaired by the adapter.
- **Input Delivery**: Ordinary tasks deliver the finite brief through a regular
  file on stdin followed by EOF. A machine-protocol adapter, such as OpenCode
  ACP, instead uses core-owned stdin for its protocol frames. The adapter
  encodes the brief into its prompt request, the core writes every frame, and
  native stdin closes when the protocol reports completion. In an ordinary
  task this machine channel has no user clarification or steering and writes no
  interaction journal. Explicit interactive tasks use a core-owned
  pipe carrying one initial brief and bounded native clarification/steering
  frames. Adapters only encode and interpret frames. Brief text is never passed
  in argv; its size limit remains 8 MiB. The original budget includes waiting
  for interaction. Native completion closes stdin; only the per-task guardian
  may stop the provider scope. No PTY or terminal scraping is permitted.
- **Argv Construction**: Built strictly as Go string slices (`[]string`), executed directly via `exec.Command` without shell wrapper or reparsing.
- **Native Review Scope**: `codex:review` persists one explicit Git target
  (`uncommitted`, a base branch, or a commit) with the request and translates
  it into the Codex review subcommand. Its required brief remains task
  evidence; Codex does not accept that prompt alongside the native target
  flag.
- **Model and Effort Selection**: `--model` and `--effort` are explicit bounded
  request fields for Codex, Claude, and AGY, in addition to profiles that
  already advertise them. They pass only through the selected adapter. Codex
  encodes effort as the TOML setting `model_reasoning_effort`; Claude and AGY
  use their native effort flags. An omitted or `default` effort is omitted from
  native argv. No provider default is inferred or recorded as an explicit
  selection.
- **Working Directory**: Set strictly to the validated canonical workspace directory (`Cmd.Dir = workdir`).
- **Launch Verification**:
  - Records the requested native permission mode, runtime path, and workspace.
  - Rechecks the provider capability and rebuilds the current launch plan
    immediately before launch. Current profiles preserve personal provider
    configuration. A changed provider path or reported
    version is accepted when the fresh capability check succeeds; the task
    policy, workspace, predicate, writable roots, and artifact declarations
    remain admission-bound.
  - Resolves the installed CLI in the task's saved authorized lookup
    environment and builds one direct command from the fresh observation. The
    installed tool runs in place under the product boundary. A missing
    executable, operating-system launch error, authentication or protocol error,
    or native resume failure is reported explicitly, with no automatic retry,
    fallback executable, or fresh session.
  - Records the final provider executable path in `provider.started.json` and
    `provider.exit`. Current runtime probes leave optional installation
    diagnostics empty; `meta.json` remains the immutable
    admission record.
  - Previously admitted tasks retain their original preparation contract.
- **Credential Safety**: Credentials, tokens, and unrelated user environment variables are never included in command arguments, logs, metadata, or committed fixtures.

## 3. Model Discovery Contract

The implemented public command is:

```text
delegate models --provider PROFILE [--cwd ABS] --json
```

`--cwd` defaults to the current directory and must be absolute when supplied.
Discovery uses the state-rooted supervisor and the `model-discovery-v1` native
inspection bound, which is five minutes to allow first-run provider model/cache
initialization. It may contact the provider CLI and creates
inspection evidence, but it does not admit a provider task or launch a
delegated turn.
This revision applies the five-minute bound only to model discovery. Required
admission inspections use a one-minute queue-inclusive bound; managed
runtime-only checks use the admitted task's budget. Existing 20-second admission journals and
model-discovery-v1 journals with the former one-minute deadline remain
recoverable with their recorded deadlines.

The JSON response contains `schema_version`, `command`, `provider`,
`observed_at`, `status`, `reason_code`, `complete`, `source`, `efforts`, and
`models`. Each model contains an exact `id`, nullable `efforts`, and optional
`name` and `default_effort` fields. `complete` means model enumeration
completed; it does not assert that effort metadata is known. A null effort list
means unknown metadata, while `[]` means the provider explicitly reported no
choices. Harness-wide efforts are not assumed to apply to every model.

The [shared discovery reference](../../skills/agent-integration/references/command-reference.md#choosing-models-and-effort)
owns public status/exit handling. Discovery is advisory and never an admission
allowlist. Listing a model does not prove account access; dispatch remains the
admission boundary.

## 4. Evidence Capture and Publication Predicates
- **Raw Evidence**: Standard streams are piped to task-owned files (`raw/stdout`, `raw/stderr`). Child output writers must complete and flush before the seal (`provider.exit`) is committed.
- **Success Criteria**:
  - Valid envelope structure (JSON/JSONL) with positive status and non-whitespace final response string.
  - Exact match of task and session identities (expected session matches provider-reported session).
  - Absence of timeout markers (e.g. `[agy] print timeout`), refusal envelopes, or fatal error payloads. A documented native transient retry (such as Codex `willRetry: true`) still requires a later successful root completion; a non-retrying error cannot be erased by later success.
  - Nonzero exit code with a success-shaped body is treated as a conflicting completion and rejected.
- **Several answers**: `internal/provider/answers` owns the only layout for a turn that gave more than one answer. One answer stays byte-exact without sections. The adapter decides which outputs are answers and whether an empty one is acceptable; the layout keeps every answer it is given, in order. Adopting it changes result bytes, so it needs a new predicate; recorded tasks keep theirs.
- **Continuation**:
  - Continuation tasks reference layer-recorded session handles from a predecessor with either a validated terminal outcome or a durable Pueue-ended observation backed by an application-owned lifetime-termination record with independently proven empty scope.
  - Canonical closed lifetime evidence of any kind with a free runner lease also authorizes handoff when publication is unknown, with no seal or outcome; sealed evidence must be collected first. A queue end or timestamp alone never authorizes handoff.
  - Budget-stop and closure evidence authorize session handoff only; `outcome.json` remains the sole task-completion authority.
  - Only a genuinely absent optional `provider.ref` permits the validated immutable requested prior session as the input reference. It is not evidence the interrupted provider resumed or persisted messages; a malformed, unreadable, or mismatched record refuses.
  - Active sessions are protected by durable session claims under `.session.lock`.
  - Continuation invokes the provider using explicit session resumption flags (e.g. `--conversation <id>`, `resume <uuid> -`, `--resume <uuid>`).
  - Provider continuation validation receives the immutable predecessor plan as
    well as its request. A versioned predicate is authoritative when native
    continuation behavior changed: CCR route-preserving v3 sessions reject a
    model override, while v1/v2 modeled sessions retain their recorded
    historical behavior.

## 5. Usage Accounting
- Usage metrics are recorded with explicit scope: `task`, `conversation-cumulative`, `main-agent`, `whole-tree`, or `unknown`.
- Missing or unreported fields remain null; they are never assumed to be zero.
- Cumulative counters from successive turns are never conflated with single-turn usage unless explicitly calculated from verified endpoints.

## Native interaction

`codex:exec` uses app-server stdio for explicit interactive requests, including
native question replies and `turn/steer` with an exact active-turn precondition.
Its invocation opts into `default_mode_request_user_input`; this changes no
user settings or permission mode. A fresh `thread/start` never names `cwd`,
because Codex would save a writable project as trusted in the user's settings;
the process directory selects the task directory instead. `thread/resume` names
`cwd`, because Codex otherwise returns to the directory saved with the thread.
A live task sends the brief only after Codex reports the task directory, the
requested sandbox and any requested model and effort; interpretation of saved
output checks none of them. Guidance carries its Delegate message ID as
`clientUserMessageId`. An accepted `turn/steer` leaves it `sent`; only the
returned user message with that `clientId`, on the task's own thread and turn,
makes it `acknowledged`. That message also separates the answer before the
guidance from the answer after it. Usage follows `codex exec`: the sum of
increases in the task turn's reported totals.
`claude:print` uses stream-json input and the documented SDK stdio host
permission handler for `AskUserQuestion` only, and retains native permission mode.
It takes guidance as a stream-json user message that is marked as not typed by a
person: `isSynthetic`, `client_composed` and no `origin`. An adapter never marks a
message as a person's; an author label proves nothing. The message ID is the native
`uuid`, and only its echo or a result that names it acknowledges the message.
`ccr:print` runs the same Claude protocol, completion policy and display inside its
own foreground launch. It owns its references, session identity, route selection
and exit 77, which stays `authentication-unavailable` when it ends an interactive
protocol before any output.
`opencode:run` uses the same ACP channel for both modes. An interactive task also
advertises form questions and, when `initialize` offers it, sends guidance as
`_session/steering`. It has its own output contract, `acp-interactive-v1`; ordinary
tasks keep `acp-v2`.
`antigravity:print` runs `agy acp` for an interactive task and print mode for an
ordinary one, both in the same conversation, described below.
`pi:json` uses Pi's RPC mode, described below.
Other adapters reject the interactive option and retain ordinary continuation.

An ACP adapter translates form questions with `internal/provider/acp/elicitation`
and keeps its own request frames, session checks and provider conventions. The
shared package shows a form only when it understands every part of it. The adapter
declines any other form and reports it.

`internal/provider/antigravity/acp` owns the interactive Antigravity turn, live and
in replay, under the output contract `acp-interactive-v1`:

- The mode, then an explicit model, then an explicit effort are set as session
  options, and the brief is sent only after Antigravity reports each value. A resumed
  session starts with Antigravity's defaults, so every turn sets them again.
- Guidance is a second `session/prompt` during the turn. This is Antigravity's own
  behavior, not an ACP rule. Antigravity then answers the earlier prompt with
  `end_turn` at once, while its text continues. The turn is over only when no sent
  prompt waits for an answer; the first `end_turn` never ends a guided turn.
- An `end_turn` answer makes guidance `acknowledged`. A JSON-RPC error makes it
  `rejected`, and the turn goes on. Nothing is sent twice. An error to the last prompt
  that waits fails the turn.
- The result is all text of the main agent, as in print mode. Each prompt answer
  starts a new section; a message still open at that moment stays whole.
- Every permission request is refused, in both modes. The launch flags already allow
  what print mode allows, so an approval here would allow more.
- Antigravity can report a failure as text with `end_turn`. The turn is rejected when
  the message before a prompt answer has the exact form of that notice. A notice in
  another form would pass as an answer.
- `--native-timeout` belongs to print mode. An interactive request that uses it is
  refused before a task exists.

`internal/provider/pi/interaction` owns Pi's command and guidance state:

- `get_state` binds the session before the brief is sent. `ready` follows the start
  of the run that the brief started.
- Guidance uses `steer`, never `prompt`, because `steer` cannot start a run or an
  extension command.
- Guidance is `acknowledged` when Pi queued it and the queue was seen empty at that
  point or later. It is `rejected` when Pi refused it, an extension consumed it, or
  Pi became idle and nothing left the queue since Delegate sent it. Otherwise it
  stays `sent`. Message texts are never compared, because extensions can change them.
- `agent_settled` ends the task only after an idle `get_state` answer, because an
  extension can start another run. Delegate asks again after a reply to an extension
  question, so the end also proves that Pi has read that reply.
- Extension dialogs are declined and reported, never answered or journaled as
  questions. While Pi closes and reads no answer, they are only reported.

Ordinary tasks run Pi's JSON mode. `internal/provider/pi/stream` owns the turn rules
of both modes, so they cannot differ by accident.

A registration's `DefaultInteractive` is the mode for a new task whose caller
chose none. Local dispatch and preflight read it, never the load of a saved
task, and registration rejects it on a profile without interaction. Automatic
selection reads it for each candidate and skips one that cannot be interactive
for the request. Schedules, remote tasks and Gateway dispatches never read it:
without a choice they are ordinary. Only `claude:print` sets it.
The saved `requested_config.interactive` stays the only record of a task's mode.
A successor may use either mode: `PrepareSuccessorCandidate` selects the output
rule for the successor's own mode, not the predecessor's. Rebuilding an existing
task still requires its recorded rule.

A question offers `Options`, answered by their own text, or `Choices`, answered
by their value; never both. Use `Choices` when the provider identifies an option
by something other than the text it shows. The core delivers the value unchanged
and refuses a label. Mark a question `Optional` only when the provider goes on
without its answer, and a request `Dismissible` only when the provider has a native
refusal. The core checks a reply against both, and against the choice limits, before
it saves the reply. Adapters do not translate labels or set the interaction
version; the runner stamps it.

Replies never authorize other tools or change permissions. Unknown native
permission requests are denied rather than converted to clarification.
Delivery reservation is durable before writing; uncertain messages are never
replayed. Native acknowledgement and completion of requested work remain
separate facts. A protocol whose provider never confirms an answer can resolve the
question once the answer is written. The core seals the closed interaction journal with stdout and
stderr; outcome.json remains terminal authority.

A fault of that journal is Delegate's own. The runner seals it under the prefix that
`transport.RecordFaultError` owns, and a predicate publishes the
`transport.RecordFaultDiagnostic` instead of blaming the provider. The verdict and the
refusal stay as they are for any other failed conversation. Seals without the prefix,
which earlier releases wrote, and the frozen predicates that publish no diagnostic keep
their interpretation.

## Blocked provider

The runner allows 2 minutes to a provider that can neither go on nor close by itself.
It applies to every native protocol. Five things start this limit:

- `InteractionUpdate.Progress` says that a question nobody can answer may hold the
  provider, and later that it went on. Pi reports it for an extension's question at
  startup, when it reads no answer.
- A conversation that failed: its input closes and it publishes no result. This
  includes a start that failed after the provider ran, and output that could not be
  saved or that ended before the turn did.
- A saved stop that the runner finds and proves durable during an interactive turn,
  because the command that saved it can end before it stops the provider. A stop that
  is only visible ends nothing, and the runner repeats the proof at its next poll. A
  turn that completes, and a provider that closes, within the limit still publishes
  the result.
- A write that shows that the provider closed its input before its turn ended. A
  turn that still completes drops the limit, and a run that starts after it brings
  the limit back.
- `transport.ClosingObserver` sees a question after a completed conversation.
  Without one, a slow but healthy close keeps its answer and has no limit.

The interaction engine decides this in one place, `limitProvider`, from the state of
the conversation after every event, never from the event itself. The budget owner in
`internal/execution` counts from the first report. Until the
provider goes on, further reports do not extend it. Going on or exiting clears it
unless it already elapsed; after a failed conversation only exiting does. A user's
budget or silence limit wins a tie. A stopped provider publishes no answer, not even
a finished one: its sealed output cannot tell this stop from a cancel. The runner
asks the guardian to stop with the existing `recovery` cause, so the task is never
reported as timed out. A guardian that cannot take the cause ends the task the same
way.

## Optional provider-output silence

The runner owns `output_silence_timeout`, independently of native provider
settings. Positive stdout/stderr reads reset its monotonic activity deadline;
healthy background work counts as silence when the caller opts in. The limit
pauses while a journaled provider question is open, blocking or not. It restarts
in full when the last open question is withdrawn, the turn ends or Delegate takes
its reply for delivery. The restart does not wait for the provider to confirm the
reply, because a question accepts one reply and a lost confirmation would leave
the turn unprotected. A limit that already elapsed is never revived. The budget
owner in `internal/execution` is the only writer of that clock. The interaction
ready deadline continues to describe wall budget only. Explicit zero disables,
omission inherits on continuation, and each successor has a fresh activity clock.
Default behavior remains unchanged. Provider-native final result events alone do
not close a turn.

## Explicit execution budgets

Adapters validate the task domain budget instead of treating zero nanoseconds
as a finite duration. Unlimited tasks keep the same native invocation except
Antigravity, whose absent native timeout maps to `--print-timeout 0s`. An
explicit native timeout remains positive and is bounded only by a finite task
budget. Historical Claude OAuth and isolated Codex profiles that prove
credential validity until execution ends require finite successor budgets.
Native turn completion and exact-session continuation retain their existing
semantics; unlimited does not create a persistent multi-turn provider process.
