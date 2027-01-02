# Refusals that name what to correct

## Paths and providers

A dispatch, `continue` or `models` refusal can carry one of these values in
`failure.reason_code`. `error` says what to change. The value does not change the
action in [task creation](result-handling.md#task-creation).

| `reason_code` | What to change |
| --- | --- |
| `brief_not_found`, `brief_not_regular` | The path given with `--brief`: nothing is there, or it is not a regular file. |
| `brief_unavailable` | The path given with `--brief` or its permissions: the file, or a folder above it, cannot be opened. |
| `brief_empty`, `brief_too_large` | The content of the brief: it needs text, and at most 8 MiB. |
| `cwd_unavailable` | The path given with `--cwd`, or the permissions of that directory and of each folder above it: you must be able to enter it. `continue` uses the directory of the earlier task. |
| `state_placement_rejected` | `--root` or `--cwd`: a task must not be able to write Delegate's own records. |
| `provider_executable_not_found` | Install the provider's CLI or add its directory to `PATH`. |
| `provider_unknown` | `--provider`: Delegate has no provider with this ID. `delegate providers` lists the valid ones. |
| `recorded_provider_unknown` | Nothing in this request: the task to continue used a provider that this Delegate does not have. Stop and report; the Delegate version that started the task can continue it. |
| `no_ready_provider` | `--auto` found no provider that can start. Run `delegate preflight --provider ID` to see why one is refused. |

A dispatch can also carry a `state_root_*` or `*_not_found` value from the next
table. `provider_capability_changed` on `provider_unavailable` is not about a value
you passed: the installed provider CLI lost a capability that the task's launch needs.

A command that reads a JSON file or `-` refuses an unusable one with
`input_file_not_found`, `input_file_not_regular`, `input_file_access_denied`,
`input_unreadable`, `input_too_large` or `input_json_invalid`. `connector_not_enabled` means that the
state root lacks the connector contract that the command needs; enabling it is a
one-way change that needs its own authorization.

## Wrong state root or ID

A command that cannot use its `--root` or finds nothing under an ID says so in
`control_fact` or `failure`. Nothing was changed and nothing is damaged by asking.
The table gives the `next_action` of `control_fact`; a `failure` beside it keeps
its own, which can be `stop_and_report`. Correct the value and run the command
again; do not create a replacement root or start the work again to get past the
refusal.

| `reason_code` | `next_action` | Meaning |
| --- | --- | --- |
| `state_root_not_initialized` | `check_root` | The directory does not exist or has no `root.json`. |
| `state_root_unsafe` | `check_root` | The directory or a file in it does not belong to you, or others can open it. The message names the mode it needs. |
| `state_root_invalid` | `check_root` | It, or a folder above it, is not a directory, or its `root.json` or lock is damaged, missing or not a regular file. |
| `state_root_schema_unsupported` | `check_root` | Another Delegate version wrote it. Use that version or a newer one. |
| `state_root_access_denied` | `check_root` | The operating system denied access to it, to a folder above it, or to the file in it that the message names. |
| `state_entry_unexpected` | `check_root` | The state root holds something that Delegate never writes at that place, such as a folder or a link among the tasks. |
| `state_entry_unsafe` | `check_root` | The named folder does not belong to you, or others can open it. It needs mode 0700. |
| `state_entry_unreadable` | `check_root` | Delegate could not open or check the named folder or entry. Check access to it and its disk. |
| `task_creation_unfinished` | `retry_later` | The task's records are not all written yet, and no work has started for it. Ask again in a moment. If it stays, the creation was interrupted: report it. |
| `task_not_found` | `check_task_id` | This root has no such task. |
| `remote_task_not_found` | `check_task_id` | This root has no remote task with this ID. `delegate remote list` shows the saved ones. |
| `workspace_not_found` | `check_workspace_id` | This root has no such workspace. `delegate workspace list` shows the saved ones. |
| `workspace_operation_not_found` | `check_operation_id` | This root has no such workspace operation. |
| `checkpoint_not_found` | `check_checkpoint_id` | This root has no such checkpoint. `delegate checkpoint list` shows the saved ones. |

The `state_entry_*` codes name the entry by its path inside the root, such as
`tasks/unexpected`: in `control_fact.name`, in `supervisor_control.first_blocker.entry`,
or in both. In `tasks`, `inspections`, `workspace-operations`
and `workspaces` it could hide work, so supervisor checks and upgrades stop until it is
corrected; an entry in `tasks` also stops `tasks prune`. In `task-refusals` and
`gateway-origins`, which hold records, it stops the commands that read those records.
Show the entry to the user. Do not move, change or delete it without their approval. Files
of other programs with a name like `.DS_Store` from macOS are ignored and need no cleanup.

An entry does not block every step. When `supervisor status` names one and its own
`next_action` is still another step, such as `repeat_abandon_upgrade`, follow that step
under its usual rules. It works without those folders, or its command refuses the entry
itself. With `stop_and_report`, the entry must be corrected first.

`delegate doctor` does not wait for a command that holds the root. It then reports the issue
`observation_incomplete` with exit 1, and `root.status` stays `present`. Run it again later.

`state_root_not_initialized` and the `*_not_found` codes need proof of absence. A damaged
record of a task that exists keeps its own evidence fault.

## A task whose guardian is gone

`control_fact.reason_code: task_guardian_lost` with `stop_and_report` means that the
Delegate process that watched the task ended without recording how the task ended, for
example after it was killed. `liveness` stays `running`, because Delegate cannot prove
that the task's processes ended. `collect` does not see this by itself: it stays at exit
`3` with `activity.reason: runner_gone`; run `status` then. Waiting, `cancel` and `continue` cannot settle it, and a
new dispatch could repeat work that is still going on. Report it: a person checks the
working directory and the running processes. After that computer restarts, run the
command again; Delegate can then record the end.
