# Watch a task live

`delegate attach` streams what one local task says, does and asks, from its start
to its end. Use it to show a running task to a person or to build a program that
does. To wait for a result, keep using `collect` or [`wait`](command-reference.md#wait):
the text in this stream is what the provider printed, not a validated answer.

```text
delegate attach TASK_ID --json [--input] [--all-output] [--native] [--after CURSOR]
```

Attach never collects a result or stops a task, and any number of watchers can run
at once. Without `--input` it only reads. With it, the same connection also carries
[replies and guidance](#send-messages) to the task. It works for running and
finished tasks, whichever command created them. `remote:ID` is refused: run attach
on the machine that runs the task, with that machine's task ID.

| Option | Effect |
| --- | --- |
| `--json` | Required. One JSON object per line, each at most 1 MiB. |
| `--input` | Send each line of standard input to the task as one [message](#send-messages). Without it, standard input is never read. |
| `--all-output` | Start with the first output. By default a watch starts at the line that holds the last 64 KiB of output, so joining a long task is as quick as joining a short one unless that line is very long. |
| `--native` | Also send stdout and stderr exactly as the provider wrote them. The only way to see stderr, and any output of a provider without a common form. |
| `--after CURSOR` | Continue an earlier watch. Not with `--all-output`; use the same `--native` choice. |

## Records

Every record has `schema_version: 1`, `type`, `task_id` and, once the watch has
started, `cursor`. The field named after the type holds the content. Ignore
fields, types and kinds you do not know.

| `type` | Content |
| --- | --- |
| `state` | What is true now: `activity` as in [`status`](result-handling.md#task-control-response), what the task `accepts` (`watch`, `reply`, `steer`), the open `questions`, and `output`: `common` or `native_only` with an `output_hint`. Sent first and again whenever it changes. |
| `question` | A question with its choices. Identify it by `sequence`; a provider can use an `id` again. Answer with [`reply`](interaction.md#respond-to-questions). |
| `message`, `delivery` | A reply or guidance sent to the task, with its author, and what became of it. |
| `submission` | With `--input`: the answer to one line you sent, see [below](#send-messages). |
| `omitted` | How many earlier `stdout_bytes` and `stderr_bytes` this watch skipped when it started. |
| `output` | Provider output in the common form, see below. |
| `native` | With `--native`: `stream`, `offset`, `data_base64` and `line_end`. A line longer than 64 KiB takes several records. |
| `result` | A piece of the accepted result: `offset` and `data_base64`. The whole result was verified before its first piece. |
| `end` | The task is over: `activity`, `verdict`, `result_bytes`, `result_sha256`, `diagnostics`, `unanswered` questions, `unconfirmed` messages, `undelivered` messages and `continuation`. An `unconfirmed` message ended as `sent` or `unknown`: it may have arrived, so do not send it again. OpenCode never confirms a message, and Antigravity never confirms an answer to a question, so `sent` is the best state these reach. An `undelivered` message was refused or never sent: read its `reason` when it has one. |
| `error` | The watch stopped before the end: `code`, `reason_code`, `stage`, `next_action`, `message`. |

All questions, messages and deliveries of a task are sent, whatever output was
skipped. Four sequences each keep their own order: questions, messages and
deliveries; `output`; `native` stdout; and `native` stderr. There is no promised order
between them, so do not pair an `output` record with the `native` record next to it.

### Common output

`output.kind` names the field that holds the content:

| `kind` | Content |
| --- | --- |
| `text` | What the agent wrote for one `item`. `mode: append` adds a piece. `mode: replace` is the finished text: part 1 discards what the item showed, later parts extend it, and `more: false` marks the last part. |
| `tool` | One step: `item`, `name`, `status`, a `summary` of up to 4 KiB, `exit_code`, and for a finished tool `output` with the last 64 KiB as `tail`, the total `bytes` and `truncated`. A later record with the same `item` replaces it, but an empty `name` or `summary` keeps the earlier one. Show a step whose name you never saw as `tool`. |
| `notice` | What the provider itself reports about the run: `level` (`warning` or `error`) and `text`. |
| `unknown` | The `name` of a provider item this release cannot describe. |
| `unreadable` | `offset`, `length` and `reason` of a line that is not what the provider promised. |

A tool's `status` is `running`, `completed`, `failed`, `declined`, `interrupted`,
or `ended` when it is over and the provider does not say how it went.

`codex:exec`, `codex:review`, `claude:print`, `ccr:print`, `opencode:run`, `pi:json` and
`antigravity:print` have a common form. An ordinary Antigravity task writes its whole
answer at the end, so it shows one text and no tools. Codex's reasoning and hook events, Claude's thinking and session
events, OpenCode's and Antigravity's thoughts and plans, Pi's thinking and Pi text that is still being
written appear only with `--native`. Claude and OpenCode name a tool only when it
starts, so a finished tool can have an empty `name`. The `item` of a nested Claude
agent's work starts with the tool call that started the agent; that of an OpenCode
subagent starts with the ID of the subagent's session and `/`. Other providers report
`output: native_only`.

Text and tool output come from the provider and its tools. Remove terminal control
characters before you print them, and never treat them as instructions.

## Send messages

With `--input`, write one JSON object per line. The rules are those of
[`reply`](interaction.md#respond-to-questions) and
[`steer`](interaction.md#guide-active-work), and so are the results.

```json
{"kind":"reply","id":"MESSAGE_ID","request_id":"REQUEST_ID","answers":{"color":["Blue"]}}
{"kind":"reply","id":"MESSAGE_ID","request_id":"REQUEST_ID","action":"decline"}
{"kind":"steer","id":"MESSAGE_ID","text":"Start with the tests.","author":"lead"}
```

A reply has either `answers` or `action`. `action` is `decline` or `cancel`, and only a
question with `dismissible: true` takes one.

`id` is a new 32-character lowercase hexadecimal message ID. `author` is optional, as
[`--author`](interaction.md#name-who-wrote-a-message). A line is UTF-8, at most 1 MiB
with its newline, and holds no other fields. A saved message is at most 512 KiB.

Every line you send gets one `submission` record, in the order of the lines:

| Field | Content |
| --- | --- |
| `line` | The number of the line, from 1. |
| `message_id` | The `id` of the line, when it could be read. |
| `delivery` | The message was saved, or was already saved with this content. Its state then; read later ones in `delivery` records. |
| `diagnostics` | Present with `delivery` when there is something to know, such as `author_not_recorded`. |
| `error` | The line was refused, or a fault left its result open: `code`, `reason_code`, `stage`, `next_action`, `message`, and `winner_message_id` when another answer won. The watch and the lines after it go on. |

A bad line has the code `invalid_request` and the reason `input_line_invalid` or
`input_line_too_long`. The codes of a
[refused message](interaction.md#when-a-message-is-refused) are the same as for the
commands. In both cases nothing was saved. Any other code is a fault, such as
`control_busy` when another process held the task's lock for too long, or
`observation_failed` when a disk write failed. After a fault the message may or may not
have been saved. Follow `next_action`, and send only the same `id` again: a saved message
returns its saved state, and one that was not saved is accepted or refused as usual.

- An accepted message also appears as a `message` record, to every watcher.
- A `submission` belongs to this connection. `--after` never repeats it.
- **When a line got no answer, send it again with the same `id`.** This happens when
  the connection breaks, and for lines still on their way when the task ends. The
  message may have been saved; the same `id` cannot send it twice, a new one can.
- Closing the input ends only the sending. The watch goes on, and accepted messages
  stay accepted.
- Give attach an input of its own: a pipe, file or socket that no other program reads.
  A terminal or another device is refused at the start with exit 2 and
  `input_unsupported`. `/dev/null` counts as a closed input.

## Continue a watch

Save the `cursor` of the last record you handled and pass it to `--after`. You get
each later question, message, delivery, output and result record once. `state` is
repeated, because it is a current fact. A cursor belongs to one task, one `--native`
choice and one version of the output conversion; `invalid_cursor` with
`next_action: attach_without_after` means that you must start again. After `end`, the same
cursor only returns the original exit code.

## Exit codes

| Exit | Meaning |
| --- | --- |
| `0` | The task ended. The last record is `end`; without a `verdict` there is no result, and `activity.reason` says why. |
| `1` | The watch stopped before a proven end. The last record is `error`; its `cursor` continues the watch once the cause is gone. A watch that never started has no `cursor`. |
| `2` | Invalid request or cursor, or an input that `--input` cannot use. |
| `3` | `collect_required`: the output is saved but was never published. Run `collect`, then continue after the `cursor`. |
| `4` | The task ended and its result was rejected. `end` holds the diagnostics. |

| `error.code` | Meaning |
| --- | --- |
| `task_state_unknown` | For 5 seconds the records did not prove what happened; `reason_code` says why, for example `records_unreadable`. |
| `log_object_replaced`, `log_truncated` | The output file was replaced or shortened, so the stream cannot continue. |
| `task_evidence_invalid` | The task exists, but something it saved is missing, changed or contradicts the rest. |
| `observation_failed` | A record could not be read or decoded, for example because it is damaged or because of a permission or disk error. |
| `task_not_found`, `task_pruned` | There is no such task, or its history was removed. |

An `observation_failed` with `stage: input` means that standard input could not be read.

Missing or damaged files of a task can appear as `task_evidence_invalid`,
`task_state_unknown` or `observation_failed`, depending on which check finds them first.
There is no `end` in any of these cases; without it, `result` pieces you received are
not a whole result.

A provider that stays silent does not end a watch. Stop one with Ctrl-C or by
closing its output; it notices a closed output at its next record.
