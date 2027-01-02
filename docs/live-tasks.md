# Work with a task while it runs

Start a task, watch it, answer its questions, guide it, leave and come back. This
page covers a task on this computer, in a terminal. An app uses the
[live task stream](api.md#live-task-stream) instead. A script that nobody watches
should [turn questions off](../skills/agent-integration/references/interaction.md#when-nobody-will-answer).

## Start a task that can ask you

A provider can ask questions, take guidance, do both or do neither: see **While it
works** in the [provider guide](providers.md). Claude does so by default; for another
provider, add `--interactive`. This brief makes the agent ask one question:

```sh
PROJECT="$PWD"
BRIEF="$(mktemp)"
cat >"$BRIEF" <<'EOF'
Use your question tool to ask me which topic to cover: purpose or structure.
Wait for my answer. Then describe that topic of this project in three sentences.
Do not edit files.
EOF
delegate dispatch --provider claude:print --brief "$BRIEF" --cwd "$PROJECT" \
  --permission read-only --budget 30m --json
```

When the response says `"task_record":"created"`, keep its `task_id`. For any other
response, see [task creation](../skills/agent-integration/references/result-handling.md#task-creation).

You cannot switch a running task to interactive. You can still watch an ordinary one.

## Watch

```sh
delegate attach TASK_ID
```

You see what the agent writes, its steps, its questions, and every message sent to it
with its author. To choose from a list of tasks instead, run `delegate tui` and press
`Enter` on a task. Both show the same conversation.

The [key table](../skills/agent-integration/references/attach.md#in-a-terminal) lists
every key. Watching never changes or stops a task, and several people can watch at once.

## Answer a question

1. Press `Enter` to go to the open question.
2. Go to a choice with its number or the arrow keys. If you can pick several, press
   `Space` on each one. You can also write your own answer if the question allows it.
3. Press `Enter`. This sends the answer, or opens the next part of a question with
   several parts.

The first accepted answer wins. If an agent or another person answered before you, your
answer is refused and the conversation shows theirs.

The time limit keeps running while a task waits for you. If the task ends first, the
question stays unanswered.

## Guide it

While no question is open, press `Enter`, write what the agent should know and press
`Enter` again. `Ctrl-J` adds a line. `Tab` moves between an open question, guidance and
the conversation.

The agent reads guidance when its provider allows, often after the running step. The
conversation shows whether the message was confirmed. Some providers never confirm one:
see [delivery states](../skills/agent-integration/references/interaction.md#interpret-delivery-precisely).
Confirmed means the agent received it, not that it followed it. Check the result.

## Leave and come back

Press `Ctrl-C`, or `q` when you are not writing. The task goes on. Run the same `delegate attach TASK_ID` to return. Text that
you wrote but did not send is still there.

To stop the task itself, run `delegate cancel TASK_ID --json`.

## Continue when it has ended

Press `Enter` in the conversation of an ended task, write what to do next, choose a time
limit and confirm. This starts a new task, with its own ID, in the same provider
conversation. The old task and its result do not change.

Not every task can be continued. See
[continuation](../skills/agent-integration/references/continuation.md) for the rules and
the command. `delegate status TASK_ID --json` on the old task names the new one under
`continued_by`.

## Get an alert when a task asks

A desktop alert appears once for each question, without setup. It names the task, never
the question or your files.

```sh
delegate alerts show --json
delegate alerts set --desktop off
delegate alerts set --desktop on
```

A task keeps the choice it started with. To run your own program for each question, or if
no alert appears, see
[question alerts](../skills/agent-integration/references/interaction.md#question-alerts).

## What is kept

Delegate keeps each task in its own folder under the state root, on this computer:

- the brief, the provider's output and the result
- questions, answers and guidance, with their authors
- what became of each alert
- text that you wrote but did not send

They stay until you remove the task's history. This shows what would be removed, and
removes nothing:

```sh
delegate tasks prune --older-than 30d --json
```

Add `--apply` to remove those tasks for good, with everything listed above. You cannot
undo it. The output counts tasks that were refused and files that still wait to be
deleted. [Task history retention](cli-reference.md#task-history-retention) explains both,
and which tasks qualify.

Your alert choice stays, and so does a small record that the task ID was used. The
provider keeps its own copy of the conversation, which Delegate does not remove.
