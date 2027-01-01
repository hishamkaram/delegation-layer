# Security and permissions

Delegate supervises tasks in a native single-user context. Provider CLIs own
accounts, configuration, extensions, and native permissions. Delegate owns task
lifecycle, its installation and supervisor, and validated result evidence.
For remote tasks, those execution owners run on the destination.

## Native permissions

`read-only`, `workspace-write` and `unrestricted` select provider-native behavior.
A new local task without `--permission` uses `read-only`; `continue` keeps the
permission of the earlier task. A task started through the
[Gateway](gateway-connect.md) without a permission uses `unrestricted`, which today
only `codex:exec` supports: it runs without a sandbox, with your account's full access.
Authorized workspace-write requests unattended commands and edits; native
access can extend beyond the selected workspace. The
[provider guide](providers.md) describes the mechanisms for each profile.

Providers load their own settings, MCP servers, plugins, and skills. Delegate
uses the native controls needed for the requested mode. It reports incompatible
commands, authentication failures, and invalid results explicitly.
A startup compatibility check does not prove successful completion.
Observing Plan mode and an unchanged workspace does not prove that an attempted
write was denied; that requires an actual native denial and independent effects.

## State and credentials

Keep the state root private and outside provider-writable workspaces and
provider runtime directories. Task records and evidence contain task content,
including questions and replies. Text that a person wrote for a task but did not
send is kept in its folder, in a private file, until it is sent or deleted. Delegate uses native provider authentication;
credentials stay in the provider's own environment.

The plugin's trusted startup hook can install Delegate's verified release
bundle. Review it through the host's trust mechanism; see
[installation](installation.md#plugin-for-codex-or-claude-code).

## Terminal workbench

The [TUI history cache](terminal-workbench.md#cache-ownership-and-privacy) stores
metadata and dated status codes outside the execution root, with private files.
It excludes prompts, results, logs, credentials and environment contents. Explicit
result/log viewers still display private task content; terminal text is sanitized
and never interpreted as a shell command. Cached observations grant no mutation
authority. Device trust, live remote operations and destructive controls require
explicit actions. Quitting the UI does not cancel admitted tasks.

## Process and result assurance

An update between preflight and launch can change the provider CLI that runs
or cause a launch error; Delegate reports that error without automatically
retrying the launch.

Task identity, bounded capture, native closure evidence, and result validation
have separate owners. A queue row ending is insufficient to prove termination.
Cooperative process scopes can lose the ability to prove emptiness after their
owner is lost; Delegate reports uncertainty instead of publishing false closure.
See [architecture](architecture.md#ownership-boundaries).

A committed outcome proves the recorded provider/evidence checks passed.
The lead must still evaluate whether the answer fulfills the brief.
Read validated descriptors using the
[result contract](../skills/agent-integration/references/result-handling.md#task-control-response);
raw logs are task evidence, not a substitute accepted answer.

## Remote trust and data

Remote execution uses an embedded SSH transport and a bounded supported SSH
configuration subset. Unknown host keys require explicit verified enrollment;
changed or revoked keys are refused. Delegate does not forward an SSH agent or
synchronize provider credentials. See [SSH support](remote-delegation.md#ssh-support).

The destination task and outcome remain authoritative. Origin connectivity,
cached observations and downloaded files do not prove execution stopped or
authorize another launch. Input snapshots and output transfers include only
explicitly selected files; retained bytes have no automatic garbage collection.
See [file selection](remote-delegation.md#dispatch-and-files) and
[retention](remote-delegation.md#storage-and-explicit-retirement) before selecting sensitive data.

## Workspace and interaction limits

Managed Git worktrees separate cooperative writes while sharing repository
metadata and other global resources. Their capture is Git-content evidence,
not a full filesystem backup or security sandbox. See
[workspace limits](../skills/agent-integration/references/workspaces.md).

A [question alert](../skills/agent-integration/references/interaction.md#question-alerts)
holds only fixed words, IDs, the provider and the deadline. The question, paths
and provider output never leave the task records for it. An alert command is the
user's own program: Delegate runs it isolated, bounded and without a shell, but
does not sandbox what it does.

[`attach`](../skills/agent-integration/references/attach.md) sends task output,
questions and answers to its own standard output, for any program that runs as the
same user. Provider output is untrusted: `--native`, text and tool output keep the
provider's bytes, control characters included. The one-line working detail in
`status` and the workbench has them removed. With `--input` it also sends what it
reads on standard input to the task, as `reply` and `steer` do, so let only programs
you trust write there. Without that flag it reads no input and writes no task record.
Its terminal screen removes control characters from everything it shows and sends only
what the person confirms with `Enter`. A paste never sends anything.

Replies answer specific native questions; steering supplies guidance within
the existing task. Neither changes permission, model, workspace, or deadline.
An uncertain delivery is never automatically repeated. The
[interaction contract](../skills/agent-integration/references/interaction.md)
owns delivery and size limits.
