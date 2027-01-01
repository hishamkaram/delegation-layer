# Refusals that name what to correct

## Paths and providers

A dispatch, `continue` or `models` refusal can carry one of these values in
`failure.reason_code`. `error` says what to change. The value does not change the
action in [task creation](result-handling.md#task-creation).

| `reason_code` | What to change |
| --- | --- |
| `brief_not_found`, `brief_not_regular` | The path given with `--brief`. |
| `cwd_unavailable` | The path given with `--cwd`. |
| `state_placement_rejected` | `--root` or `--cwd`: a task must not be able to write Delegate's own records. |
| `provider_executable_not_found` | Install the provider's CLI or add its directory to `PATH`. |
| `no_ready_provider` | `--provider auto` found no provider that can start. Run `delegate preflight --provider ID` to see why one is refused. |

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
| `state_root_invalid` | `check_root` | It is not a directory, or its `root.json` or lock is damaged or missing. |
| `state_root_schema_unsupported` | `check_root` | Another Delegate version wrote it. Use that version or a newer one. |
| `state_root_access_denied` | `check_root` | The operating system denied access. |
| `task_not_found` | `check_task_id` | This root has no such task. |
| `workspace_not_found` | `check_workspace_id` | This root has no such workspace. `delegate workspace list` shows the saved ones. |
| `workspace_operation_not_found` | `check_operation_id` | This root has no such workspace operation. |
| `checkpoint_not_found` | `check_checkpoint_id` | This root has no such checkpoint. `delegate checkpoint list` shows the saved ones. |

These codes need proof of absence. A damaged record of a task that exists keeps its
own evidence fault.
