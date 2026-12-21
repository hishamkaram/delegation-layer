---
name: agent-integration
description: As lead, load before deciding whether to keep or assign substantive research, planning, implementation, testing or review. Discover Delegate Teams passively where applicable. Load before choosing tools or provider skills for work assigned to another agent, model or separate harness session, including named CLIs, consultations, comparisons and debates. Use Delegate unless another integration was explicitly chosen. Load before managing Delegate Teams or schedules, selecting Members, interpreting Delegate receipts or observing, collecting, replaying or continuing Delegate tasks. Do not classify an admission, even provisionally, before reading this skill and its task creation rules. Recheck at phase changes and after compaction. Ordinary same-harness subagents and tool questions stay local. For Delegate installation upgrades and recovery, use delegate-upgrade first or this skill's fallback if installed alone.
---

# Delegation Layer

## When to use

Before each action below, including a mid-task switch or a return after
compaction, check which guidance still applies. Reuse the complete visible
skill. If missing or cut, use the native Skill loader when available,
otherwise read the whole installed file in one read. If the skill catalog
is missing, use the known installed path. Before a step, read its linked
procedure or indicated section in full unless already visible. A path,
summary or earlier read is insufficient.
If required guidance is unavailable, report what is missing and pause only
the dependent work. This does not require a configured Team.

For an existing Delegate task or receipt, load this skill before interpreting
the evidence or choosing a next action. Keep the recorded root and selection
without Team discovery. Do not classify admission, even provisionally,
until you read and apply [task creation](references/result-handling.md#task-creation).
Apply those rules before observation or retry and [continuation](references/continuation.md)
before a follow-up. Never poll an unknown or uncreated task. Preserve stops,
budget each new turn and [report](#completion-report) the verified result or
blocker. A pending response is not completion.

The lead responsible for the user's request loads this skill and discovers
Teams before deciding whether to keep or assign substantive research, planning,
implementation, testing or review work, including work it expects to do itself,
even when no Team, worker or provider is named. Follow the passive procedure
below. For external work, including collaboration you choose, load this skill
before choosing tools or invoking a provider-specific skill or plugin. Use
Delegate even if earlier advice suggested launching the provider directly.
A named CLI identifies the destination; discover its provider ID through
Delegate. “CCR” or “Claude Code Router” means `ccr:print`; read
[CCR guidance](references/ccr.md).

Skip automatic discovery for quick answers, tool or configuration discussion,
explicit native-only or no-delegation instructions, and named providers, models
or integrations. Resolve an explicit Team/Member target without comparing
other Teams. An agent working from a bounded brief or assignment skips
discovery unless that assignment explicitly grants work-allocation authority.

Ordinary subagents inside the current harness remain available, even when that
harness is named. A separate CLI session uses Delegate, including another
instance of your current harness. Discussing, documenting, or configuring a
tool is local work. Respect an explicit user choice of another integration.

Teams and native skills complement each other: Teams supply Member execution
defaults; the selected provider loads its own available skills and configuration
under the requested permissions. Delegate does not copy or synchronize skills.
Before managing Teams or selecting a Member, read
[Teams](references/command-reference.md#teams). Management is passive unless an
explicit mutation is requested; ordinary delegation needs no Team setup.

Before managing recurring tasks, read the [schedule commands](references/command-reference.md#schedules)
and the independent [scheduler runtime](references/command-reference.md#scheduler-runtime).

For a Codex lead that calls Delegate itself, use the
[one-time native rule setup](examples/codex-lead.md). A sandbox denial is not
authorization to change permissions or make the state root writable.

For Delegate installation upgrades and upgrade-related recovery, use the
`delegate-upgrade` skill. If only this skill is installed, read the bundled
[upgrade workflow](references/delegate-upgrade.md). Ordinary delegation remains
under this skill.

## Boundaries

- Preserve the requested destination, exact model ID, effort, permissions,
  workspace, and state root. Do not guess ambiguous model IDs.
- Delegate owns task lifecycle and evidence. Providers and users own their CLI
  installations, accounts, settings, extensions, and native sessions.
- Permissions request native behavior, not an independent sandbox.
  `workspace-write` authorizes unattended commands and edits; native access
  can extend beyond the workspace.
- A `stop_and_report` ends that attempt, not investigation of its cause.
  Follow [failure diagnosis](references/result-handling.md#failure-diagnosis)
  without another generic troubleshooting request: inspect bounded evidence,
  distinguish facts from uncertainty, and propose a concrete next step.
  Do not retry, substitute an integration, or change configuration without
  authorization covering that action. Independent requests may proceed.
- Observe through Delegate `status`, `collect`, or `events`; do not use
  process searches or Pueue commands. Delegate manages its supervisor.
- Keep credentials and unrestricted private provider output out of briefs,
  options, control responses, and messages.

## Operating procedure

### 1. Verify the control CLI

```sh
command -v delegate && delegate --version
```

If missing or unusable, report the blocker and stop dependent discovery and
external work. Continue independent authorized local work; never substitute it
or another integration for explicitly requested external work. This skill does
not install or repair the CLI. A trusted plugin startup hook normally handles bootstrap.

### 2. Discover Teams before deciding how to handle substantive work

The responsible lead follows [automatic Team discovery and Member selection](references/team-selection.md)
before deciding whether to keep or assign each substantive phase, even when it
expects to keep all work local. Read afresh for each new substantive work
decision or batch where discovery applies. Keep the exceptions in
[When to use](#when-to-use). Do not require the user to mention Teams. Discovery alone
starts no work. Prefer a suitable Member for work being assigned to a separate
worker; keep work the lead retains local.
An explicit native-only request or another integration choice wins.

Preserve explicit Team/Member targets. A named provider or model without a Team
stays direct, without automatic Team flags that could change native defaults.
Resolve named destinations through `providers --json` and existing model
discovery. Without a selected Member or named destination, ordinary `--auto`
remains available. Catalog support is not host readiness; normal work needs no
separate preflight.

Keep provider defaults when model/effort were not requested and are not
required. For an explicit choice or natural-language model name, read
[model selection](references/command-reference.md#choosing-models-and-effort).
An exact requested ID passes unchanged even when discovery omits it. Ask for
an exact ID only when a name remains ambiguous.

For work likely to need questions or guidance, read
[interaction](references/interaction.md) before dispatch and use `--interactive`
when supported. Check clarification and steering separately; automatic
interactive selection does not require steering support.
For explicit native Codex review, read
[review scope](references/command-reference.md#codex-review).

### 3. Prepare separate paths and a finite brief

Use a supplied brief or write the worker's bounded assignment and acceptance
criteria to a regular file. Identify the worker's bounded assignment and explicitly
forbid further recruitment unless that assignment authorizes decomposition.
Workers and native subagents do not discover Teams or recruit merely because
they receive this skill; only the agent assigned to allocate work does so.
Do not copy the orchestration request into worker briefs. These instructions
guide the provider; they are not an independent sandbox or recruitment guard.

For ordinary task, schedule, observation, interaction, and continuation commands,
omit `--root`; the CLI owns default-root resolution for the user's configuration
context, independently of the project cwd. Do not assemble a default path, use a
sample path or shell fallback, or treat ambient `DELEGATE_ROOT` as authority.
Only pass `--root` when the user explicitly supplies a root or existing work has
an already recorded custom or historical root; preserve that exact path for
every command concerning that work. Never search other roots for an old task.
Task IDs separate tasks; do not invent per-task or per-project roots. The state
root must remain outside provider-writable workspaces, provider runtime
directories, and temporary trees they may write.

Prepare paths and dispatch in one tool invocation; shell variables may not
persist between calls. Use saved absolute paths in later calls. Do not use
process substitution or ephemeral `/dev/fd` paths for briefs.

For independent parallel writes, choose managed worktrees unless the user
explicitly chooses shared coordination. Read
[workspaces](references/workspaces.md) before creating or attaching one.
To fork current uncommitted content, the Lead follows
[checkpoint before fork](references/workspaces.md#checkpoint-before-fork).
A worker must not checkpoint a workspace its own turn holds.

### 4. Dispatch one supervised turn

Use the [read-only task example](examples/read-only-task.md), or its
[authorized write variation](examples/workspace-write-task.md). The
[command reference](references/command-reference.md#dispatch) owns flags and defaults.

**A time limit is optional; choosing a budget is mandatory.** Every `dispatch`,
`continue`, `preflight`, and `schedule create` requires the lead to supply one:

- `--budget 20m` sets a 20-minute execution deadline; the duration is the lead's choice.
- `--budget unlimited` runs without a Delegate execution deadline.

There is no default. Omitting `--budget`, leaving it empty, or passing `0` does
not mean unlimited. Each new turn needs its own choice, including `continue`;
the predecessor's budget is not inherited.

Unlimited work stays supervised and cancellable, and ends when the provider
finishes its turn. Provider token, cost and quota limits remain independent.
See [execution budgets](references/continuation.md#execution-budgets) for
control/startup bounds, output-silence policy and historical finite-only profiles.

Capture each response and exit status once in the original invocation.
Never dispatch again to recover output or discover the prior exit code.
Keep concurrent requests independently associated; see
[parallel reviews and debates](references/collaboration.md).

**Before classifying admission, observing or retrying, read and apply
[task creation](references/result-handling.md#task-creation).**
A task ID alone is not creation. That reference owns admission decisions,
including the same-root supervisor migration exception, workspace waits,
resource refusals, and uncertain creation. A failed continuation retains its
original command and intent.

### 5. Observe and collect

Follow [observation decisions](references/result-handling.md#observe-and-collect)
with the created task ID, using the CLI default for ordinary work:

```sh
delegate status TASK_ID --json
delegate collect TASK_ID --watch 5s --json
```

For work bound to an explicit custom or historical root, add its exact
`--root` to both commands under the [root rule](#3-prepare-separate-paths-and-a-finite-brief).

Apply the owning decision order before waiting: terminal outcomes and concrete
errors, cancellation/timeout/interruption, interaction, then pending
observation. Keep collection in the foreground until completion or a reported
blocker; detach only when requested and retain the exact task IDs and root.
A pending watch is not success. Read the complete validated answer and check
the requested deliverables before claiming completion.

For several workers, use [passive multi-task wait](references/command-reference.md#wait)
instead of handwritten polling loops. Readiness is not provider success;
inspect each summary and collect results through the normal result rules.

### 6. Continue a timed out or interrupted turn

Read [continuation](references/continuation.md) for eligibility, cancellation
precedence, and exact-session follow-up. Preserve the root and choose a new
budget on every `continue`, for example `--budget 20m` or `--budget unlimited`.
Replace the `BUDGET`
placeholder in returned `continue_command` guidance with that choice before
running it. Then apply [task creation](references/result-handling.md#task-creation) to the
successor response. Never replace an uncertain or failed continuation with a
fresh dispatch.

## Comparisons, debate, and follow-up

Choose a finite scope and number of rounds. Collect each participant's actual
result before giving it to another participant as challenge material. Keep
attribution and failed/blocked requests visible. Use each participant's own
predecessor for an exact-session follow-up. The
[collaboration reference](references/collaboration.md) owns coordination examples.

## Details when needed

- [Commands and discovery](references/command-reference.md)
- [Optional Teams and Members](references/command-reference.md#teams)
- [Remote devices and tasks](references/command-reference.md#remote-tasks)
- [Task/result decisions](references/result-handling.md), including conditional offline recheck
- [Continuation](references/continuation.md)
- [Interaction](references/interaction.md)
- [Managed workspaces and checkpoints](references/workspaces.md)
- [Managed workspace example](examples/managed-workspace.md)
- [JSON examples](examples/json-results.md)

## Completion report

Use observed responses and validated evidence. Report each original task ID,
returned provider ID, admission/liveness/publication fields, terminal outcome,
evidence descriptors, and any successor or blocked authentication state.
For a `not_created` stop, name the requested destination and preserve its
saved JSON failure with sensitive content redacted. Report the evidence-backed
cause or what remains unknown and a specific next step; do not invent paths
or infer installation, authentication or configuration from rejection alone.
