# Questions and guidance during an active task

Use this reference when an external task may need clarification or guidance
before it finishes, including planning, consultation, and debate. Use only
Delegate commands; do not open a terminal session with the provider.

## Choose the transport

Read the selected provider's `interaction` capability and
`interaction.supported_modes`. `clarification` and `steering` are independent.
Clarification answers a provider's native structured question; steering sends
new guidance to an open turn. `codex:exec`, `claude:print`, `ccr:print`,
`opencode:run` and `antigravity:print` advertise both; `pi:json` advertises steering only. A running task can
offer less, for example no questions when Claude or a CCR route runs without Claude's
question tool, or no guidance when the installed OpenCode does not support it: read
`interaction.capabilities` of the task. Use the returned capabilities
for the selected provider and mode rather than assuming the two are paired.
Add `--interactive` to dispatch when the chosen provider and permission mode
support the interaction you need, also when it is the provider's default. Keep the user's exact provider, model,
effort, workspace, permission, and budget.

Without a named provider, `dispatch --auto --interactive` selects among
providers that support interaction; it does not require steering. It skips
`ccr:print` without `--model`; with one, it can pick `ccr:print`, which reads the
model as a CCR alias, so name the provider when you name a model. When steering
is needed, explicitly select a provider advertising `steering: true`. If a
named provider lacks the needed capability, explain that limit without denying
any supported clarification. When native continuation is available, offer a
later bounded turn through `continue` as an alternative. Never replace the
requested provider or change the interaction workflow silently.

In the worker brief, explicitly request **native structured clarification**:
"Use your native question tool to request clarification and await its answer.
Do not ask only in final text or a progress message and then sleep: the lead
can answer structured requests, not an unstructured prompt. If the question
tool is unavailable, report that blocker and finish instead of waiting."
Assign the actual work directly; the worker should not start another delegate.

No change is needed for self-contained tasks that do not need mid-turn input.
A continuation is a new eligible turn; it does not enable a channel on an
already running task. Distinguish an unsupported provider capability from a task
that was not admitted as interactive, a closed turn, or the absence of a native
question. A printed question alone is not a pending reply request.

Codex 0.180.0 can also ask inside an ordinary message and then wait. That question
has no request to `reply` to and raises no alert; it shows as text in
[`attach`](attach.md). Answer it with [`steer`](#guide-active-work).

Without an interactive channel, a provider can skip a native question and finish
anyway. Put decisions that matter in the brief. `opencode:run` reports a skipped
question with the [`question_unshown` diagnostic](result-handling.md#observe-and-collect);
an ordinary `antigravity:print` task skips it without any report. A Pi extension cannot ask in an
ordinary `pi:json` task, and nothing reports what it skipped. In an interactive one
its question is declined and [reported](result-handling.md#observe-and-collect).

## How the mode is chosen

Every task is either `interactive` or `ordinary`. Delegate settles the mode
before it creates the task, and the mode never changes afterwards.

| Command | `--interactive` | `--interactive=false` | Neither |
| --- | --- | --- | --- |
| New `dispatch` | Interactive | Ordinary | The provider's default; with `--auto`, the picked provider's |
| New remote `dispatch` | Interactive | Ordinary | Ordinary |
| New Gateway dispatch | Interactive | Ordinary | Ordinary |
| `continue` | Interactive | Ordinary | The predecessor's mode |
| `dispatch` repeated with an existing `--id` | Must match the saved task | Must match the saved task | The saved task's mode |

Schedules take neither flag, and their tasks are always ordinary.

Each provider has its own default; a new `claude:print` task is interactive. Run `preflight` to see what your installed version
uses: it names the mode in `interaction_mode`. The
[provider guide](https://github.com/hishamkaram/delegation-layer/blob/main/docs/providers.md)
lists the defaults of the newest version. Pass the mode explicitly when it matters,
because a default can change. Delegate does not infer the mode from the terminal, a
script or the calling agent.

`dispatch`, `continue` and `preflight` name the mode in `interaction_mode`. After
a failure the field is either absent or the mode Delegate settled for this
request; it does not establish which mode a saved task uses.

An unsupported mode is refused before a task is created; it is never changed for
you. If the provider's default is interactive but this request cannot be, the
`dispatch` refusal has `failure.reason_code: default_interactive_unsupported` and
its error names the default. Repeat the request with `--interactive=false` for an
ordinary task, or correct what `failure.code` names: an unsupported permission mode, or a
working directory or brief that is not UTF-8. `--auto` skips a provider
whose interactive default cannot serve the request and gives this refusal only
when no provider is picked. `dispatch --resume-task` follows the New `dispatch`
row; use `continue` to keep the predecessor's mode.

### When nobody will answer

A provider can be interactive by default, as `claude:print` is. Its task may stop, ask,
and wait until someone answers or its budget ends. With `--budget unlimited` that wait
has no end.

Pass `--interactive=false` on every new task whose questions nobody will read and
answer while it runs, such as one from a CI job, a script, or an agent that detaches
or cannot send replies:

```sh
delegate dispatch --provider "$PROVIDER" --brief "$BRIEF" --cwd "$WORKSPACE" \
  --permission read-only --budget 30m --interactive=false --json
```

An agent that collects in the foreground and can reply, or ask its user, does answer.
It does not need the flag.

Pass it for every provider, because a default can change. It changes nothing where the
default is ordinary. Elsewhere:

- `schedule create` refuses the flag. Scheduled tasks are always ordinary.
- `continue` keeps the predecessor's mode. There the flag makes the follow-up of an
  interactive task ordinary.
- A `dispatch` repeated with an existing `--id` must match the saved task, so repeat
  the original command unchanged.
- New remote and Gateway tasks are ordinary unless you ask for an interactive one.

## Respond to questions

1. Save the admitted task ID and state root. Run `collect TASK_ID --watch 30s
   --json` with that same root. Exit 3 is pending, not completion. Collection
   returns early when there is an outstanding native question.
2. Read `interaction.pending_requests`. Use the returned request ID, question
   IDs, `options` or `choices`, `multiple`, `min_choices`, `max_choices`,
   `optional` and `free_text`; do not invent or guess IDs.
3. Answer facts already supplied by the user or verified during the task.
   Ask the user for missing preferences, business decisions, new scope, or
   authorization. Do not guess an answer to keep the worker moving. A question
   reply does not approve tool access or change the task's permission mode.
4. Write one JSON object mapping **every question ID in that request** to an
   array of answer strings. You may leave out a question marked `optional`, which
   skips it; `{}` skips them all when every question is optional. A single-choice
   question takes one value. With `multiple`, give each value once and respect
   `min_choices` and `max_choices`. An answer that does not fit is refused with
   `failure.reason_code: answers_do_not_match`, and the question stays open:
   correct it and reply under a new message ID. Answer
   `options` with the exact option text. Answer `choices` with the `value` of a
   choice and show its `label` to a person; a label sent as the answer is
   refused, even with `free_text`, with
   `failure.reason_code: answer_is_option_label`. The question is still open:
   reply with the value under a new message ID. `free_text` permits any other
   answer that is not blank.
   Example:

   ```json
   {"color": ["Blue"], "sections": ["Summary", "Evidence"]}
   ```

5. Allocate a new 32-character lowercase hexadecimal message ID and save it
   together with the exact answers. Submit the reply:

   ```sh
   delegate reply "$task_id" \
     --request "$request_id" --answers "$answers_file" \
     --id "$message_id" --json
   ```

   A provider can use a request ID again. For a local task, add
   `--question-sequence N` with the `sequence` of the question's event, from
   `events` or [`attach`](attach.md#records): the reply is then refused with
   `failure.reason_code: question_replaced` if another question is open by now.

6. Keep collecting. A receipt is not task completion. Only the task's
   authoritative `outcome` establishes the final result.

### Refuse a question

When the request has `dismissible: true`, a reply can refuse it instead of
answering. Use `--decline` to refuse to answer or `--cancel` to close it without a
decision, in place of `--answers`:

```sh
delegate reply "$task_id" --request "$request_id" --decline \
  --id "$message_id" --json
```

The provider may end its turn after that. OpenCode does, and its task is then
rejected with the `turn_ended_after_question` diagnostic. To let the work go on
without an answer, skip the optional questions instead. Antigravity skips the question
and goes on. A request that is not
dismissible, such as every Codex and Claude question, refuses both flags with
`failure.reason_code: question_needs_answer` and stays open. Refuse a question only
when the user decided so.

Follow the main skill's [root rule](../SKILL.md#3-prepare-separate-paths-and-a-finite-brief)
for dispatch, collection, reply, and steering. The examples use the CLI default;
preserve an explicit custom or recorded historical root for all of them.
The variables stand for actual values saved from this task;
reassign them in each shell invocation if your tool does not preserve variables.
A pending response without questions means keep collecting, not inspect OS
processes or dispatch a replacement task.

## Question alerts

When a task asks a question, Delegate shows one desktop alert on the machine
that runs the task. It is on by default and needs no setup. Each question gets
one alert, without reminders, and the alert can stay on screen after the answer.

The alert holds fixed words, the task ID, the question's request ID and number,
the provider and the answer deadline. It never holds the question, a path or
provider output. Read the question with `collect` or `events`.

```sh
delegate alerts show --json
delegate alerts set --desktop off
delegate alerts set --command /absolute/program --timeout 10s
delegate alerts set --clear-command
```

The choice is one record per state root and covers every provider. `set` changes
only what it names. A task keeps the choice it started with. These are the
user's settings: change them only when the user asks.

`--command` also runs the user's own program once per question. It runs directly,
without arguments or a shell, from its parent directory, under a time limit of
at most `1m` (`10s` when not chosen). It receives one JSON object on standard
input: `schema_version`, `kind: question_waiting`, `message`, `task_id`,
`request_id`, `question`, `provider` and, for a task with a time limit,
`deadline`. Only the PATH, HOME, TMPDIR, LANG and LC_* environment entries are
passed on, and its output is discarded.

`status` reports each channel under `alerts`. `alerts.desktop` and
`alerts.command` say whether the task uses the channel. `alerts.questions` lists
the newest 16 questions; `omitted_questions` counts older ones:

| Delivery | Meaning |
| --- | --- |
| `off` | The task does not use this channel. |
| `pending`, `sending` | Not tried yet, or being tried now. |
| `accepted` | The system or the program took the alert. This does not prove that a person saw it. |
| `failed`, `timed_out` | It was refused, or it did not finish in time. |
| `unavailable` | There is no desktop to show it on, or the program is missing or not executable. |
| `not_sent` | The task ended before the alert was tried. |
| `may_not_have_arrived` | It was tried, but nothing proves the outcome: for example after a crash, or when the system could not run the program. |

Delegate records an attempt before it sends, so it never sends the same alert
twice, even after a restart. An alert never changes the task: when one fails, the
question stays open and the task keeps waiting for the answer. If Delegate cannot
save an attempt or its result, for example on a full disk, the alert stays
`pending` or `sending` while the question is open. `alerts.problem`
is `setting_unreadable` when the saved choice could not be read, so the task
sent nothing, or `not_recorded` when the task's records name no alerts, for
example because an earlier release started it.

`alerts set` exits 2 and changes nothing when a value is not allowed, for example
a command that is not an absolute path or a `--timeout` without a command. Fix
the value and repeat it. Both commands exit 1 when the saved choice cannot be
read; the error says which file to remove to return to the default choice. The
commands are local; run them on the machine that runs the tasks.

On macOS the alert comes from Script Editor, whose notifications the user can
allow or silence in System Settings. On Linux it needs a desktop session with a
notification service.

## Guide active work

When `interaction.capabilities.steering` is true and the task is active, put
additional guidance in a brief file. Allocate and save a new 32-character
lowercase hexadecimal `steering_message_id` for this new message, distinct from
reply IDs and earlier steering IDs. Submit it; for a lost response, follow the
[delivery rules](#interpret-delivery-precisely) with the same ID and content:

```sh
delegate steer "$task_id" \
  --brief "$guidance_file" --id "$steering_message_id" --json
```

Steering is guidance to the existing turn. It does not change provider, model,
effort, workspace, permission, or budget. Once the turn ends, use `continue`
for another authorized turn instead. Do not cancel and redispatch simply to
send guidance.

Claude reads guidance when the running tool ends, or answers it after its current
answer. The second case gives the result one more section, marked
`origin=guidance`; read [every section](result-handling.md#observe-and-collect). If
that later turn fails, the task is rejected and no answer is published, not even the
first one. The task ends when Claude has no work left and does not wait for a message that Claude
dropped. Claude is told that Delegate passed the message on and that nobody verified
its author, so the model can still decline it.

Pi reads guidance after its current tools finish or, while it writes an answer, after
that answer. The result then holds both answers as separate sections. A message that
Pi finished without reading is `rejected`; the finished answer still counts, so send
the message with `continue` if it still matters.

Antigravity takes guidance at once, also while a command runs. Text that it was
writing stays in the result, and the answer to the guidance follows as its own section.

## Name who wrote a message

Several people and agents can write to one task. Add `--author LABEL` to `reply`
or `steer` so readers can tell them apart. The label is 1 to 128 bytes of text
without control characters or outer spaces. It is the sender's own claim, not
proof of identity. Without it, Delegate records the surface used: `cli`, `tui`
or `gateway`. Human output shows a message without a label as `unknown author`.

A task started by an earlier Delegate release, or one on a remote machine that
runs an earlier release, cannot store a label. Delegate sends the message
without it and adds the `author_not_recorded` diagnostic. The diagnostic is only
about the label: read `delivery` and `error` to learn whether the message was
accepted, and do not resend an accepted one.

## When another answer won

The first accepted reply to a question wins. A later reply with another message
ID is refused with `failure.reason_code: request_already_answered` and
`failure.next_action: stop_and_report`, also after the question or the task
ended. `failure.winner_message_id` names the accepted reply. Read that message
in `events` and report it; do not send another reply to the same request.

## When a message is refused

`reply`, `steer` and [`attach --input`](attach.md#send-messages) refuse a message
with the same `code`. The refused message was not saved. `reason_code` is present when
the code alone does not say what to do:

| `code` | `reason_code` | What to do |
| --- | --- | --- |
| `interaction_unavailable` | `task_not_started`, `interaction_not_ready` | The provider cannot take messages yet. `next_action` is `retry_later`: send the same message again once `interaction.capabilities` shows the ability. |
| `interaction_unavailable` | `task_not_interactive` | The task was started without `--interactive` and never takes messages. |
| `interaction_unavailable` | `clarification_unsupported`, `steering_unsupported` | This task takes no answers, or no guidance. `interaction.capabilities` of the task shows what it takes; another task of the same provider can take more. |
| `interaction_closed` | | The task takes no more messages. See [continuation](continuation.md). |
| `interaction_conflict` | `request_already_answered` | [Another answer won](#when-another-answer-won). |
| `interaction_conflict` | | The message ID is already used for other content or another author. |
| `interaction_request_invalid` | `answer_is_option_label` | Send the `value` of the choice under a new message ID. |
| `interaction_request_invalid` | `answers_do_not_match` | A required question has no answer, a question is unknown, or an answer is not one it takes. Correct it under a new message ID. |
| `interaction_request_invalid` | `question_replaced` | The question you named is over, and the provider asked again under the same request ID. Read the open question and answer that one under a new message ID. |
| `interaction_request_invalid` | `question_needs_answer` | The provider takes no decline or cancel for this question. Answer it. |
| `interaction_request_invalid` | `message_too_large` | A saved message is at most 512 KiB. Shorten it, or name a file the task can read. |
| `interaction_request_invalid` | | The request ID is not an open question, or the text is empty. Compare the message with the open request. |

## Interpret delivery precisely

| State | What it establishes |
| --- | --- |
| `queued` | Delegate durably accepted the message; native delivery is pending. |
| `unknown` | Delivery was reserved or attempted, but its result is uncertain. |
| `sent` | The native input write completed; no native acknowledgement is established. This is the final state of every OpenCode message and of an answer to an Antigravity question, because neither is confirmed. |
| `acknowledged` | A correlated native response acknowledged the message. For guidance, Codex returned the message as model input, Claude reported that the model read it, Pi took it from its queue, or Antigravity answered it. It never proves that the model followed guidance: check the result. |
| `rejected` | The message could not be delivered or the native protocol rejected it. Read the reason. |

Guidance to Codex stays `sent` after Codex accepts it, until Codex returns it.
If the task ends first, it stays `sent`: report its delivery as unconfirmed,
because Codex may still have read it, and do not send it again. Tasks started by Delegate 0.14.0 or earlier show `acknowledged`
as soon as Codex accepted the guidance.
Guidance to Claude that stays `sent` was written but never confirmed as read, for
example because a hook dropped it during a tool.

If a submission response was lost, repeat the **same message ID, exact content
and author** to recover its receipt. Never allocate a fresh ID to retry an
`unknown` delivery. Delegate will not replay an ambiguous native write.
Changed content or another author with an existing ID is a conflict. Observe the task instead
of guessing whether it consumed the message.

`events TASK_ID --after SEQUENCE --watch 30s --json` returns a bounded event
page. Save the returned `cursor` for the next page. Events and interaction
state are progress evidence, not a replacement for `collect` and `outcome`.

Waiting for an answer consumes the original execution budget; it does not
pause or extend it. An open question does pause an opt-in
[output-silence limit](continuation.md#output-silence-policy). `interaction.deadline` shows the recorded wall-clock
boundary when execution has started. If the task ends while waiting, the open
questions move from `interaction.pending_requests` to
`interaction.unanswered_requests`. That means unresolved at the end; `deliveries`
shows whether an answer had been sent. A task started by an earlier release does
not list them. Do not reply to an ended task. Follow the ordinary continuation guidance only when
Delegate reports the task resumable. Preserve any verified answers in the new
brief; uncertain delivery must not become an automatic replay.

## Diagnostics of an interactive task

For `opencode:run`, locate the task's raw stdout with public `logs` and read only the
record at the reported `event` line. Report its text with the result if it answers the
brief:

- `question_declined`: Delegate could not show a question, so it declined it.
- `turn_ended_after_question`: the turn ended after a question, usually because the
  question was declined or cancelled. The task is rejected.
- `guided_message_left_out`: an earlier message may be a finished answer, but it is
  not in the result.
- `guided_message_may_be_progress`: an earlier message in the result may only report
  progress.

`question_declined` means the same for an interactive `antigravity:print` task.

`extension_question_declined` on an interactive `pi:json` task means that a Pi
extension asked a person something and Delegate declined. Read the question with
[`attach`](attach.md) and check whether the declined step matters for the result. A
rejected result with `startup_blocked_by_extension` means that such a question kept
Pi from starting. Report it: the user must change or disable that extension before
the task can run, or run it as an ordinary task. `extension_question_at_exit` means
that an extension asked while Pi was closing. A committed result is complete. With
a rejected or timed-out one, read what Pi wrote with `attach` before you repeat the
work.

## After an upgrade

An event watch or terminal workbench left open from the earlier release cannot
read interactive tasks started by the new one and reports an error. Restart it.
A remote machine with an earlier release takes only answers: a refusal or a reply
that skips every question is refused before anything is sent.
Tasks started before the upgrade stay readable and still accept replies.
