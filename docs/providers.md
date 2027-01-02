# Provider guide

Choose a profile for its native behavior and supported options.
Install and authenticate each provider through its own setup guide.

| Profile | Permission mode | Read-only mechanism | Request options | While it works | Default mode | Native command |
| --- | --- | --- | --- | --- | --- | --- |
| `antigravity:print` | `read-only`, `workspace-write` | `native-plan` | `continuation`, `model`, `effort`, `native-timeout`, `interactive` | `clarification`, `steering` | `ordinary` | `agy` print mode; interactive tasks `agy acp` |
| `codex:exec` | `read-only`, `workspace-write`, `unrestricted` | `native-sandbox` | `continuation`, `model`, `effort`, `interactive` | `clarification`, `steering` | `ordinary` | `codex exec`; interactive tasks `codex app-server` |
| `codex:review` | `read-only` | `native-sandbox` | `review-target`, `model`, `effort` | None | `ordinary` | `codex exec review` |
| `ccr:print` | `read-only`, `workspace-write` | `native-plan` | `continuation`, `model` (required alias), `effort`, `interactive` | `clarification`, `steering` | `ordinary` | CCR foreground launch |
| `claude:print` | `read-only`, `workspace-write` | `native-plan` | `continuation`, `model`, `effort`, `interactive` | `clarification`, `steering` | `interactive` | `claude` print mode |
| `pi:json` | `read-only`, `workspace-write` | `tool-allowlist` plus disabled extensions for read-only | `continuation`, `model`, `effort`, `interactive` | `steering` | `ordinary` | `pi --mode json`; interactive tasks `pi --mode rpc` |
| `opencode:run` | `read-only`, `workspace-write` | `native-plan` | `continuation`, `model`, `effort`, `interactive` | `clarification`, `steering` | `ordinary` | `opencode acp` |

**While it works** lists what an interactive task can do: with `clarification` the
provider can ask you something and wait for your answer, and with `steering` it takes
guidance. They are the most a profile offers; a task can have less, as the sections
below say. [Live tasks](live-tasks.md) shows how to use them. **Default mode** is the
mode of a new local task when you do not
[choose one](../skills/agent-integration/references/interaction.md#how-the-mode-is-chosen).

For catalog/capability fields and readiness limits, use
[discovery](../skills/agent-integration/references/command-reference.md#providers-and-capabilities).
For model IDs, effort metadata, and discovery exits, use
[model selection](../skills/agent-integration/references/command-reference.md#choosing-models-and-effort).
A catalog entry is not proof of installation, authentication, or completion.
For [remote tasks](remote-delegation.md), the destination user's installation,
configuration and login must support the selected profile. Origin readiness
does not prove destination readiness.

## Shared compatibility behavior

Delegate runs the installed provider under its supervision and checks required
native behavior. Providers and users own installations, updates, accounts,
settings, extensions, and native sessions. A reported release number is an
optional diagnostic.

Permissions select native controls. Workspace-write requests unattended
commands and edits, and native access may extend beyond the workspace.
The [security guide](security.md) describes assurance limits.
Claude's read-only acceptance observes native Plan mode and actual reads;
its receipt keeps write-denial enforcement explicitly unverified.
Previously admitted tasks keep their recorded contracts; a new continuation
uses the calling environment and must preserve the exact session.
Use the [continuation guide](../skills/agent-integration/references/continuation.md)
for eligibility and recovery.

Native MCP connections, hooks and enterprise policy stay provider-owned. A
refused tool can be a valid native result; it need not reject the entire task.
Check the actual tool decision and side effects. A synchronous pre-tool hook
can prevent an action; a post-tool failure cannot undo an action already taken.
Local task-scope closure does not establish cancellation of a remote MCP job.

In an interactive task, and in an ordinary OpenCode task, Delegate and the provider
hold a conversation. If it fails, the task publishes no result, and the provider gets
2 minutes to close. Then Delegate stops it, even with an unlimited budget. Your own
limit still applies if it comes first.

## Antigravity

Setup: [official CLI guide](https://antigravity.google/docs/getting-started?tab=cli).

Read-only selects native `--sandbox --mode plan` without a bypass.
Workspace-write uses accept-edits with native permission bypass.
An explicit native print timeout fits inside a finite task budget. With an
unlimited budget and no native timeout, Delegate passes `--print-timeout 0s`
to wait until the turn completes. Trust, account settings and MCP configuration
remain native.

Use the same Delegate commands and Team selections from SSH or a desktop
terminal. Native preparation preserves the caller's `SSH_CONNECTION`,
`SSH_CLIENT` and `SSH_TTY` indicators when present and adds none when absent.
These indicators are recorded with the task's launch context; credentials and
unrelated environment values remain filtered. Antigravity selects its own
authentication flow, so authenticate its CLI in the context used for dispatch.
A validated login failure is reported as `authentication-unavailable`.
Previously admitted tasks retain their recorded context; a new continuation
uses its current caller's context.

An ordinary Antigravity task can ask a question that nobody sees. It skips the
question and continues, and Delegate cannot report it: with Antigravity 1.6.4, a task
that asked a question returned the same JSON fields as one that did not, and wrote
nothing to stderr. If a decision matters, put it in the brief or use an interactive
task.

With Antigravity 1.6.7, a final answer above about 190 KB loses its end, in ordinary
and interactive tasks alike, and nothing reports it. Ask for a file when you expect a
very long answer.

### Interactive tasks

`--interactive` lets you answer Antigravity's questions and guide it while it works,
in both permission modes. The task then runs `agy acp`, checked with Antigravity
1.6.7; with a release that lacks this command the task is rejected. `continue` can
switch a conversation between ordinary and interactive turns either way. The
[interaction reference](../skills/agent-integration/references/interaction.md) owns
the commands.

- **Questions.** You choose one of the offered values or type your own answer.
  Declining or cancelling skips the question, and Antigravity goes on without an
  answer. A form that Delegate cannot show is declined, and the result carries
  `question_declined` with the line of the request.
- **Guidance.** Antigravity takes guidance at once, also while a command runs, and the
  command is not stopped. It can answer while that command still runs and once more
  when it ends.
- **Delivery.** Guidance becomes `acknowledged` when Antigravity answers it. This does
  not prove that the model followed it. An answer to a question stays `sent`, because
  Antigravity never confirms one.
- **Permissions.** They mean the same as in an ordinary task. An answer never allows a
  tool, and Delegate refuses every permission request, because the launch already
  allows what an ordinary task may do.
- **Time limit.** `--native-timeout` works only for ordinary tasks. With an interactive
  one, Delegate refuses it with `unsupported_option` before a task is created. Use
  `--budget`. An interactive turn that continues an ordinary one drops its native
  timeout, and later turns do not get it back.
- **Model and effort.** A model ID that names one effort while `--effort` names another
  is rejected before the brief is sent.

When guidance arrives while Antigravity is writing, the result keeps that text and the
later answer, each with a header that says whether it answers the brief or followed
guidance.

Antigravity reports some failures as ordinary text. Delegate rejects a turn whose last
message has the form of such a notice. If a later release words it differently, the
notice can appear as the answer, so read the result before you rely on it.

## Codex

Setup: [official quickstart](https://developers.openai.com/codex/quickstart).

`codex:exec` maps Native `unrestricted` to the native `danger-full-access`
sandbox selection and retains the existing mappings for `read-only` and
`workspace-write`. Ordinary tasks support non-Git directories. For advertised
interactive modes, `--interactive` uses the app-server with clarification and
steering. `continue` can switch a conversation between ordinary and interactive
in either direction, in every permission mode. Byte-cwd support is separate; a JSON-only native protocol that cannot
preserve the path refuses explicitly.

New Gateway-v2 requests default to unrestricted; unrelated local CLI defaults
remain read-only. Requested/effective permission, recorded intent and containment
are separate Native facts. A legacy record without intent does not reveal whether
its resolved mode was explicitly requested. Unsupported profiles refuse before
launch; choosing a narrower mode is an explicit new request. Source/fixture
validation does not establish installed-provider or Cloud acceptance.

All three kinds of Codex task, ordinary, interactive and review, have a
[common output form](../skills/agent-integration/references/attach.md#common-output)
for `attach` and the working detail. It follows Codex 0.180.0; an item it does not
know shows as `unknown`. Some earlier releases wrote web searches with a repeated
field; those lines show as `unreadable`. Neither affects the task's result.

A fresh interactive task does not change Codex's `config.toml`. Codex trusts a
project only after you approve it there; until then, interactive tasks skip that
project's `.codex/` configuration, hooks, rules and MCP servers. Delegate
0.14.0 and earlier named the task directory when starting the Codex thread. For
a fresh `workspace-write` or `unrestricted` interactive task, Codex then saved
the project as trusted without asking. This applied to a Git checkout and to a
directory with a `.codex` folder or a configured project root marker.

Upgrading does not remove those entries. To review them, open
`$CODEX_HOME/config.toml` (`~/.codex/config.toml` by default) and look for:

```toml
[projects."/path/to/project"]
trust_level = "trusted"
```

Delete the entries you did not approve. A task in a linked or managed worktree
saved the path of the main repository. Codex does not record who added an entry,
so Delegate neither edits nor reports them.

Interactive setup checks stop a task before Delegate sends the brief. The
rejected result carries one of these diagnostics. Fix the cause, then dispatch a
new task. If the refused task was itself a continuation, run `delegate continue`
on it instead to keep the conversation. Changing the permission always needs a
new task.

- `startup_directory_mismatch`: Codex reported a directory other than the task
  directory, for example because `codex` on `PATH` is a script that runs `cd`
  first. Stop the command from changing directory.
- `full_access_unconfirmed`: Codex did not confirm full access for an
  `unrestricted` task. Check for a Codex policy that limits permissions, or
  request `workspace-write`.
- `sandbox_unconfirmed`, `model_unconfirmed` or `effort_unconfirmed`: Codex
  reported another sandbox, model or effort than the task requested. Check for a
  Codex policy or configuration that changes it. A model or effort the task did
  not request is not checked.

Interactive and ordinary tasks report the same usage fields, taken from Codex's
own totals. A model call that guidance interrupts may not appear in those totals.
Malformed usage adds a warning. If Codex reports no usage, the result has none.
Neither rejects an answer.

Guidance is `acknowledged` only when Codex returns it as model input, and a
refusal shows Codex's reason; see
[delivery states](../skills/agent-integration/references/interaction.md#interpret-delivery-precisely).
If Codex finishes an answer and guidance then leads to another one, the result
keeps both, in order. It starts with `[delegate responses v1]`, and a line such as
`[delegate response result_index=1 origin=guidance bytes=13]` precedes each
answer. A single answer is the exact result, without such lines.

Codex does not always say whether a message is an answer or progress. Such a
message is left out when guidance and then another answer follow it. The result
then carries the `possible_answer_omitted` diagnostic; `event` is the line of the
first such message in the task's `raw/stdout`, and `offset` is its byte position.

A missing Codex sign-in rejects ordinary and interactive tasks with the same
`provider_authentication_failed` diagnostic. Run `codex login` in the context the
task uses, then start a new task. An interactive task reports the same diagnostic
when the service refuses the login. If your Codex configuration selects a custom
provider with its own token, renew that token instead; `codex login` does not
change it.

`codex:review` is native read-only Git review with an explicit target. Delegate starts
it with Codex's read-only sandbox, whatever sandbox your Codex configuration selects.
See [review scope](../skills/agent-integration/references/command-reference.md#codex-review).
A linked-worktree sandbox can deny Git staging/committing when metadata lives
outside the checkout; managed capture can still record file changes. The Lead
can explicitly authorize Git through `workspace exec`.

A Codex lead can dispatch local Delegate workers through the same CLI after
the user approves a native execution rule. Follow the
[Codex lead setup](../skills/agent-integration/examples/codex-lead.md) for the
absolute-path rule, its authority, and bounded result reads. Delegate does not
install rules or change the lead's requested sandbox.

## Claude

Setup: [official quickstart](https://code.claude.com/docs/en/quickstart).

Read-only selects native plan mode; workspace-write selects
`bypassPermissions`. Claude loads its own settings, tools, extensions,
MCP servers, and login. Permission bypass does not prove that a managed sandbox
is disabled; this profile currently refuses unrestricted execution rather than
silently running narrower.

A new task on this computer is interactive: Claude can ask you a question and wait, and
take [guidance](../skills/agent-integration/references/interaction.md#guide-active-work).
A script or job that nobody answers must pass `--interactive=false`: see
[when nobody will answer](../skills/agent-integration/references/interaction.md#when-nobody-will-answer).
An interactive task needs a working directory and a brief in UTF-8. `continue` can switch
a conversation between ordinary and interactive in either direction.

An interactive task has these limits with Claude Code 2.1.358:

- It ends when Claude has answered and no background agent works. Claude can still
  finish a background command after that, but a question it asks then cannot reach you:
  Claude is told so and goes on without an answer.
- A wake-up that Claude sets for itself never comes. Use a Delegate
  [schedule](../skills/agent-integration/references/command-reference.md#schedules).
- Claude gets no tools to enter or leave its plan mode, because nobody can approve a plan
  there. A read-only task still gives its plan in the answer.

A hook of yours that runs on submitted prompts also sees guidance and can block it.
Claude reports a block only for guidance that starts its own turn; Delegate then marks
the message `rejected`. A message that the hook stops with `continue: false` is marked
`rejected` too, but its text stays in the conversation, so Claude can still see it in a
later turn.
Guidance that starts its own turn needs Claude Code 2.1.268 or later: an older version
does not state which message it answered, or in which order, and Delegate then rejects
the task. Interactive tasks started by an earlier release still accept
answers, but no guidance.

Ordinary and interactive tasks have a
[common output form](../skills/agent-integration/references/attach.md#common-output)
for `attach` and the working detail. It follows Claude Code 2.1.358.

Validated root follow-up answers and answers to guidance are published with the
caller's answer in native order. Read the complete payload, including every attributed section;
a progress update is not completion. Native background-agent follow-ups are
part of that invocation, separate from recurring background-task scheduling.
Earlier tasks retain their recorded interpretation.

Verify required plugins actually loaded before relying on them. A completed
download or startup fetch alone does not establish readiness. If a headless
first start defers loading, close that invocation before explicitly starting
another; Delegate does not automatically redispatch it.

Claude's [headless stop behavior](https://code.claude.com/docs/en/headless#stop-a-run-with-sigterm)
can preserve native transcript state without returning a final result. That
transcript is separate from Delegate's captured output, terminal outcome and
continuation eligibility. Do not treat transcript retention as a successful
cancelled task or as proof that an unfinished tool's output was captured.

A provider-created worktree is separate from a Delegate-managed workspace.
The launch directory does not prove a command's later working directory.
Preserve native worktrees through the provider's workflow. Managed capture
records content from its registered checkout; it does not back up every native
worktree or the complete commit history. See
[managed workspace capture](../skills/agent-integration/references/workspaces.md).

## Pi

Setup: [official coding-agent guide](https://github.com/badlogic/pi-mono/tree/main/packages/coding-agent).

Read-only selects native `read,grep,find,ls` tools, disables extensions, and
uses a session directory outside the workspace and Delegate state.
Malformed or overlapping session configuration refuses preparation.
Workspace-write selects built-in `read,bash,edit,write` tools.
Pi owns extensions, authentication, and permissions; no independent filesystem
sandbox is added. Continuation requires the exact recorded session and workspace.

`--interactive` runs Pi's RPC mode, which accepts
[guidance](../skills/agent-integration/references/interaction.md#guide-active-work)
while Pi works. Tools, extensions, model, effort and session directory are the same
as for an ordinary task, and `continue` can switch a conversation between the two
modes. Pi has no native question tool, so `reply` is refused.

### Pi extension questions

A Pi extension can ask a person for a choice, a confirmation or text. Delegate
never answers for a person. In an interactive task it declines the question at
once, shows a warning in `attach` and adds the `extension_question_declined`
diagnostic to the result. Pi continues the way the extension handles a declined
question. An ordinary task has no way to ask, as in Pi's own JSON mode.

While Pi is starting it reads no answer. A question with its own time limit ends by
itself. After one without a limit, Pi either exits at once or waits. Delegate stops
a waiting Pi 2 minutes after the first such question unless the task's own limit
comes first. Either way the result is rejected with `startup_blocked_by_extension`.
Read the question with `attach`, then change or disable the extension.

An extension can also ask while Pi closes. Pi reads no answer then, and the result
carries the `extension_question_at_exit` diagnostic. If Pi closes by itself, the
answer is published as usual. If a question without a time limit keeps Pi open,
Delegate stops it after the same 2 minutes, or your own limit does so first. A task
stopped this way has no result; `attach` still shows what Pi wrote.

An extension can also start another run after Pi finished. Delegate checks once
whether Pi is still working and includes a run that has started by then. A run
started later is not part of the task.

## OpenCode

Setup: [official docs](https://opencode.ai/docs/).

The `opencode:run` profile launches native `opencode acp` over stdio.
Read-only selects plan mode and rejects native permission requests;
workspace-write selects build mode and answers with an offered `allow_once`.
Model and effort must be acknowledged before the prompt. OpenCode owns its
configuration, plugins, MCP servers, and authentication.

Continuation uses `session/resume` for the exact session, never a fresh
session fallback. Root answer selection excludes child-session output.

### Interactive tasks

`--interactive` lets you answer OpenCode's questions and guide it while it works,
in both permission modes. `continue` can switch a conversation between ordinary
and interactive turns either way. The [interaction reference](../skills/agent-integration/references/interaction.md)
owns the commands.

- **Questions.** You choose from a question's options, or type your own answer when
  the question allows it. OpenCode marks its questions as optional: a reply that
  leaves a question out skips it, and OpenCode goes on. Declining or cancelling instead ends
  OpenCode's turn, so the task is rejected. The diagnostic
  `turn_ended_after_question` then names the line of the question.
- **Questions that cannot be shown.** Delegate shows text, one choice and several
  choices. It declines any other form instead of guessing, and the result carries
  `question_declined` with the line of the request. OpenCode's own question tool
  sends no other form.
- **Permissions.** An answer never allows a tool. Permission requests are handled
  as in an ordinary task.
- **Guidance.** Available when the installed OpenCode offers it; otherwise the task
  reports `steering: false`. OpenCode reads guidance before its next message. A
  running command finishes first.
- **Delivery.** OpenCode never confirms an answer or that the model followed the
  guidance, so a delivered message stays `sent`.

Guidance can arrive while OpenCode is writing an answer. The result then keeps
that answer and the later one, each with a header that says whether it answers the
brief or followed guidance. Two diagnostics mark the cases that OpenCode's output
leaves unclear. `guided_message_may_be_progress` means that a kept message was
followed by a tool call, so it may report progress. `guided_message_left_out` means
that a message followed by a tool call is not in the result. OpenCode began it after
it took the guidance, but may not have read the guidance yet. Both give the line in
the task's `raw/stdout`.

### Refused permissions

OpenCode ends the turn when a client refuses a permission that the main session
asked for, so the read-only task fails. By default OpenCode asks before it reads
`.env` files; your own `ask` rules add more cases. The rejected result carries
the `permission_refused` diagnostic, which names each kind of action that was
refused, such as reading a file or running a command. `event` is the line of the
first refused request in the task's `raw/stdout`, and `offset` is its byte
position. That record holds the exact file, command or tool; the diagnostic
leaves them out because they can be private. Actions of MCP servers and plugins
usually appear only as "use a tool".

A refusal inside a subagent stops that subagent, not the main session. The task
can still complete, and its result then does not mention the refusal.

OpenCode does not end the turn for an action its own rules deny: it tells the
model and continues. To let read-only tasks continue without an action, add
`deny` rules that cover it to your
[OpenCode permissions](https://opencode.ai/docs/permissions/). Put them after any
`ask` rule that also matches, because the last matching rule wins. For the
default `.env` case:

```jsonc
{
  "permissions": [
    { "action": "read", "resource": "*.env", "effect": "deny" },
    { "action": "read", "resource": "*.env.*", "effect": "deny" },
    { "action": "read", "resource": "*.env.example", "effect": "allow" }
  ]
}
```

A rule uses OpenCode's own action name, which can differ from the kind in the
diagnostic. For example, if you set `external_directory` to `ask`, reading a file
outside the project is reported as reading a file, but the rule to change is the
`external_directory` one.

These rules apply to every OpenCode session that uses that configuration, not only
to Delegate tasks. Otherwise, reword the task so it does not need the action, or
use `workspace-write` if OpenCode may also change files. Other rejections keep
their own diagnostic, usually `provider_failed`. For any provider,
`interaction_record_failed` means that Delegate could not read or save its own record
of an interactive task. It is a fault or a limit of that record, not a failure of the
provider.

### Questions nobody saw

An ordinary OpenCode task has nobody to show a question to. When the model asks
one, OpenCode cancels it and tells the model to continue without an answer, so
the task can still succeed. The result then carries the `question_unshown`
diagnostic. The answer itself does not change. `event` is the line of the first
such report in the task's `raw/stdout`, and `offset` is its byte position. That
record holds the question; the diagnostic leaves it out because it can be
private. If the answer matters, give it in a continuation or a new brief.

A question from a subagent is reported the same way. A question that your
OpenCode rules deny is not reported, because OpenCode refused it instead of
failing to show it.

The diagnostic has these limits:

- Delegate recognizes OpenCode's exact message, which was the same in the
  releases checked from 2.0.28 to 2.6.7. If a later release changes it, the
  diagnostic stops appearing and the task otherwise behaves the same.
- A plugin tool that fails with the identical message is reported too.
- A question may be missing if a background subagent asked it after the main
  answer was finished, if a subagent left over from an earlier turn asked it, or
  if it was asked inside an OpenCode script tool.
- A task keeps the result it was first collected with. Results collected by an
  earlier Delegate, and tasks admitted under the older `acp-v1` contract, do not
  gain the diagnostic.

## Claude Code Router

Setup: [CCR project](https://github.com/hishamkaram/claude-code-router).
Both CCR and Claude Code must be installed with a configured provider route.

`ccr:print` uses CCR's foreground provider-only route with a required model
alias. Read [CCR model selection](../skills/agent-integration/references/ccr.md).
Read-only uses plan mode; workspace-write uses `bypassPermissions`.
This adapter uses foreground work, not CCR detached jobs.

An interactive task keeps the same launch and adds Claude's stream protocol, so
questions, guidance, results and `attach` output work as described for
[Claude](#claude). Whether the model follows guidance depends on the route.
A route without Claude's question tool offers no questions; guidance still works.
A continuation can change the mode and keeps the recorded route.

A route-preserving continuation retains its recorded route and refuses an
override that changes it. Historical modeled sessions resolve their alias
through the caller's current configuration. If the installed CLI no longer
supports the recorded route contract, report the returned refusal.
CCR's foreground exit and validated Claude stream must both indicate success.

## Live acceptance

Contributor-only commands and the meaning of pass/blocked/failure are owned by
[contributing](contributing.md#native-and-cli-scenarios).

## Adding a provider

Use the [adapter contributor guidance](contributing.md#provider-changes).
