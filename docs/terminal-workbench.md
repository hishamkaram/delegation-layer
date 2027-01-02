# Terminal workbench

Run `delegate tui` in a terminal to browse and control Tasks, Teams, Schedules
and System resources. It calls the same application owners as the CLI; opening
it does not dispatch work, start a scheduler, or repair a supervisor. The
[frontend/history diagram](../diagrams/terminal-workbench/index.html) shows how
browsing and explicit effects reach their existing owners.

```sh
delegate tui
```

The header shows the resolved state root, current project directory and build
version. The ordinary CLI default root applies. For an intentional separate
store, use `delegate --root /absolute/state tui`. The Team catalog keeps its
own configuration scope; changing the execution root does not select a Team.
See [root selection](cli-reference.md#advanced-explicit-and-historical-roots).

Opening the workbench never applies an update to an existing installation and
never cancels a task. It opens the release in use and prints a line if a newer
one is ready; run `delegate upgrade` when it suits you. The first start after a
Homebrew or npm installation still installs that release. It lets tasks of an
earlier installation finish first, or follows the `ask` or `manual`
[task policy](cli-reference.md#installation-upgrades) if you chose one. A running scheduler or connector keeps
checking for updates by itself: see [updates](installation.md#updates).

Terminal stdin **and** stdout are required. Redirected input/output fails with
exit `2`, before entering the terminal interface. Use ordinary commands with
`--json` for scripts; `tui` has no JSON mode. These docs describe current main;
check `delegate help tui` in your installed build before using it.

## Navigation and forms

| Key | Action |
| --- | --- |
| `Tab` / `Shift-Tab`, or `1`–`4` | Switch view. |
| Up / Down, or `k` / `j` | Select a row. |
| `Enter` | Open the conversation of a task on this computer. Any other row opens its details. |
| `i` | Open the details of the selected row. |
| `a` | Open available actions for the view and selected row. |
| `/`, then `Enter` | Apply metadata search; `Esc` cancels editing. |
| `n` / `p` | Next / previous page, when available. A page move can interrupt a background refresh. |
| Left / Right | Pan whole Tasks columns when the table overflows; Task ID stays visible. |
| `c` in the Tasks list | Show full history coverage and dated-evidence limitations. |
| `r` | Refresh the current view. |
| `d` / `o` | Show invocation diagnostics / completed operation results. |
| `?` | Show key help; another key closes it. |
| `Esc` | Return from details, actions, forms or a conversation. In the list, close the conversation beside it. |
| `q` outside an editor, or `Ctrl-C` | Begin orderly quit. |

Forms use `Tab` / `Shift-Tab` to change field, `Ctrl-O` to show advanced
options, and `Ctrl-S` to review. Review shows the exact resource, workspace,
provider, requested model, permission and budget before `Enter` submits.
Task dispatch, continuation and schedule forms require a positive budget duration
or `unlimited`; leaving the budget blank is rejected.
`Esc` returns to editing. Text inputs keep `q` as text. Long previews scroll
with arrow keys. Tasks use an aligned table with Task ID, Provider, State,
Admission, Publication and Created columns; Liveness is in the row details. Rounded single-line borders frame
each view, with a continuous divider beside the selected-task pane. At 110
columns the table fits at its full column widths; at 155 columns and at least
20 rows it shows a grouped detail pane. An open conversation changes this
layout, see [below](#conversation-of-a-task).
Narrower layouts keep a shortened Task ID column visible while Left/Right pans
whole remaining columns. Indicators show hidden columns. Full IDs remain in
details and action previews; display truncation never changes action targeting.
Open row details retain their action target when history refreshes, even if
that row leaves the current page. Returning to the list restores actions for
the current list selection. Coverage and operation-feedback screens offer no
row-specific actions.
Below 38 columns or 12 rows, resize to continue.

Colors follow the terminal's palette and background. Active tabs, pane titles
and detail headings use cyan. Within each independent lifecycle dimension,
admitted and committed are green, rejected/failure states are red, and running
or pending are yellow. `waiting for you` is bold and yellow. Unknown, not
observed and ended stay neutral. Selection uses bold reverse video for contrast;
labels, `>` and fault markers retain meaning without color. Below 16 rows, the optional status footer moves into the
compact header strip so warnings, controls and task rows remain visible.
Diagnostics/results counts come first, followed by pagination and refresh
activity, ahead of coverage text.

Task previews resolve effective Team defaults through the same resolver used
by admission. If the selected Team changes before admission, the operation
refuses the changed selection; review the new values rather than resubmitting
blindly. The UI does not substitute another provider, model or permission.

## Conversation of a task

[Live tasks](live-tasks.md) walks through answering, guiding and continuing a task.

`Enter` on a task of this computer shows what it says and does, its questions and
the messages sent to it. It is the same screen as
[`delegate attach`](../skills/agent-integration/references/attach.md) in a
terminal, with the same keys and rules for answers, guidance and a new task that
continues it. Only an interactive task asks questions and takes guidance; any other can
only be watched. The **Interactive** field of a start form is blank for the
[default mode](providers.md) of the provider, or for an ordinary task on another device.
`true` and `false` choose a mode, and the confirmation names it. Once a task has ended, it can be continued if its provider and its end
allow that.

- From 100 columns and 20 rows the list stays on the left with Task ID and State.
  A smaller terminal shows the conversation alone.
- `Esc` first leaves the text you write, then gives the keys back to the list. In a
  smaller terminal it also closes the conversation.
- With the keys in the list, Up and Down show the conversation of the next task, or
  the details of a task on another device. The workbench follows one task at a time.
- The list goes on refreshing. A refresh never switches the conversation, also when
  its row moves or leaves the page.
- Text that you have not sent stays with its task and question, also after you quit
  the workbench. See [how attach keeps it](../skills/agent-integration/references/attach.md#in-a-terminal).
- Leaving never stops the task or a message that is being saved. If that message is
  then refused, the workbench says so and keeps it under `o`.

Rows of tasks on this computer therefore have no reply or guidance forms. Tasks on
other devices keep them. **Reply to clarification by ID** and **Steer active turn by
ID** stay in the actions of the view, for a task that the list does not show, an
answers or brief file, or another author label.

## What each view controls

| View | Actions |
| --- | --- |
| Tasks | Local/origin-reference history; exact-ID inspection, collection, published result preview, log descriptors and bounded log content, cancellation, conversations with answers and guidance, interaction events, any/all wait, local continuation and eligible offline recheck; local and remote dispatch forms. |
| Teams | User/project scoped list and definitions, register/update/delete, project default show/set/clear. Definition inputs support a file or inline JSON. Updates/deletes carry the observed revision. |
| Schedules | List, definition, health, history, execution and quota policy; create, pause, resume and delete. Creation supports existing Team selection, failure-hook and timeout options. |
| System | Compiled providers/capabilities, explicit model discovery, doctor/preflight, devices list/probe/trust, supervisor and scheduler controls, managed workspaces, checkpoints and remote data controls. |

The [command reference](cli-reference.md) and its linked contracts own operation
semantics. Unsupported remote continuation/recheck are disabled with a reason.
Use **Select Team project** to choose the explicit project directory for Team
listing and new forms. Outside Git, also supply its containing non-Git project
root. Selection is validated before it changes this view; the summary shows the
chosen context. Project row actions retain the exact directory/root they were
opened from, even if you switch later. This changes only the session view, not
the execution root or saved configuration. A Team revision conflict requires
reloading and reviewing the current definition.
Schedule definitions remain immutable; pause/delete do not cancel admitted tasks,
and resume clears an active hold under the existing scheduler rules. Host
readiness and per-schedule health stay separate.

Scheduler `serve` / `run` are foreground commands, shown as guidance rather
than launched by a UI button. Start the host in an independent terminal or tmux
pane using the [scheduler walkthrough](getting-started.md#recurring-tasks).
Supervisor `ensure-owner` still requires a prepared persistent user context
outside task-owned scope. Native provider settings, accounts, authentication
and permissions stay in the provider's own tools; the TUI adds no settings store.

Device probe/trust and live remote inspection require explicit actions; browsing
never starts background SSH. Verify the exact fingerprint independently before
confirming trust. Remote retirement previews and applies the selected
origin/destination/both scope through the existing active-use checks.

Workspace exec takes **one argument per line**, including the executable on the
first line. One final newline ends the last argument; each additional trailing
blank line encodes an empty argument. Interior empty arguments and literal
spaces/quotes are preserved. It does not parse a shell command or expand variables. It retains
the existing finite budget and captured output. Release, forget, remove,
retirement, migration and stop actions require reviewing the resource and scope;
the UI does not add a general filesystem cleanup command.

## Task history is a dated search view

History searches task metadata across the selected execution root, including
existing origin remote references. It does not discover every task on another
machine. Search covers IDs, provider, requested model/effort, workspace, Team,
Member and remote device. Example:

```text
codex publication:committed order:observed
```

Choose `order:created` (default) or `order:observed` to sort by validated creation
time or the original last-observed timestamp. Switching search/order resets the
page cursor. Observation order never supplies a missing creation date.

The State column shows what each task is doing, with the same
[states as `delegate status`](../skills/agent-integration/references/result-handling.md#task-control-response).
It is read with the visible rows and is never stored in the history database, so
a row that was not refreshed yet says `not observed`. While a task on this computer
works, its details can also show **Working on**: the newest running tool
or line of text. For a starting task the line shows the newest warning, if there is
one.

Supported status filters are `admission:`, `liveness:`, `publication:` and
`status:`. They match **last-observed catalog values**, which can differ from a
new visible-row observation. Admission, liveness and publication remain
independent. Passive evidence can leave liveness `undetermined`; the UI does not
infer running from a missing outcome. Use explicit **Inspect live status** when
you need the existing status command's live supervisor/remote checks.

A completed metadata discovery pass may still include reported entry faults; it
does not certify that every record is healthy. A consumer cleanup failure before
database closure keeps the handles and allows retrying that cleanup. A physical SQLite close failure instead retains custody
and requires process restart; a second close cannot prove the driver retried.

The compact coverage bar reports indexed, observed, unobserved and fault counts.
Press `c` for scan time, ordering and complete limitations. The search bar shows
the applied query; cancelling an edit leaves both that query and its page cursor
unchanged. While a changed search is loading, or if it fails, retained rows are
marked `Previous results` and keep their previous query label. If a page move
fails, the displayed page and selection stay in place so you can retry the move.
To move another page, press the key again after the current page move finishes.
A row with no observation says `not observed`, separately from an
observed `unknown` state. A `!` marks a fault, including retained observations
whose visible refresh failed. Details group identity, request/context, evidence
and faults/limitations without opening provider payloads automatically. While
metadata discovery is incomplete, ordering means recent **among indexed
records**, not globally newest. Records without a validated creation time stay
explicitly unknown rather than borrowing filesystem or observation times.
Discovery and observations advance in bounded batches, including observation
progress during a long initial metadata scan. This is eventual coverage, not an
atomic snapshot or a guaranteed refresh latency. Teams and Schedules search
only their loaded page; their summaries say so.

Visible rows refresh passively while browsing, also beside a conversation;
forms/details retain their current view. A read failure preserves the last valid observation and shows the fault.
When the read succeeds again, the row clears its observation warning. The catalog
reports its own fault counts, and a separate metadata warning can still appear.
Remote rows use the origin's recorded observation time until explicit live
inspection. Cached rows never authorize mutations: actions validate through the
existing source owners.

### Cache ownership and privacy

The disposable history database lives outside the execution root:

- Linux: `$XDG_CACHE_HOME/delegation-layer/history/v1/`, or
  `~/.cache/delegation-layer/history/v1/` when unset.
- macOS: `~/Library/Caches/delegation-layer/history/v1/`.

It uses a root-path-derived filename and validates the source root identity.
Directories are private (`0700`); the database and sidecars are private (`0600`).
It retains metadata and bounded status/failure codes, **no prompts, results,
provider logs, credentials or environment contents**. SQLite may use its own
temporary storage during large scans; the cache-directory mode does not define
system temporary-directory policy.

One elected session writes the catalog. Other sessions read committed pages
and maintain in-memory visible observations. Refresh task discovery requests
another scan; Rebuild disposable history cache replaces only this owned cache,
and defers while another session holds it open. Neither action deletes source
tasks. Invalid source identity blocks further effects until the context is
reopened. An unavailable cache is shown explicitly; exact-ID actions remain
available. A newly absent execution root is never initialized just for browsing.

Published results and raw logs open only through explicit bounded viewers.
Logs are private task content and are never indexed. Terminal control sequences
from stored/provider text are escaped or stripped; viewing text does not execute
shell commands or populate the clipboard. See [security](security.md).

## Quitting and unresolved operations

Switching views, closing forms or quitting does not cancel an admitted task or
stop the independently owned scheduler/supervisor. Cancellation is an explicit
task action. Orderly quit stops new UI work, cancels cooperative reads and waits
for operations that may change state or retain cleanup ownership. Those
operations keep their existing deadlines; the UI adds no deadline to dispatch
or continuation.

If an operation remains unresolved, the closing screen lists it. Press `f`, then
`Enter` to force exit, or `Esc` to keep waiting. After terminal restoration the
CLI prints resource references and supported inspection commands on stderr.
Preserve those references and inspect the same operation; do not automatically
retry an uncertain admission. If cleanup custody is retained, further effects
are blocked and the interface reports that a restart is required.

The first `SIGINT`, `SIGTERM` or `SIGHUP` begins orderly shutdown with a
30-second grace; a second signal or expiry takes the force path. Terminal
restoration cannot be guaranteed after `SIGKILL` or terminal disappearance.
External `SIGQUIT`, `SIGSTOP` and `SIGTSTP` are not supported restoration paths;
there is no suspend key.

| TUI exit | Meaning |
| --- | --- |
| `0` | Normal completed quit. |
| `1` | Runtime, terminal or cleanup error. |
| `2` | Invalid arguments or non-terminal input/output. |
| `3` | Forced exit with unresolved UI operations; inspect printed references. |
| `128 + signal` | Signal-triggered exit (`130`, `143`, `129` for INT, TERM, HUP). A verified terminal disconnection also exits `129`. |

These are TUI exits, separate from [collect's pending/rejected
exits](../skills/agent-integration/references/result-handling.md#exit-codes).
