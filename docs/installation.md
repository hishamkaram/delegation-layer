# Installation

Use guided setup for a standalone installation, or the plugin for integrated
startup. Provider CLIs and their native logins remain yours to install and manage.

These repository docs describe current main. The
[latest published release](https://github.com/hishamkaram/delegation-layer/releases/latest)
can lag main; repository instructions do not prove a change is in your installed build.

## Recommended standalone setup

Requires Node.js 18 or later on Linux or macOS:

```sh
npx --yes delegation-layer setup
```

Choose global scope for use across projects. In a terminal, setup asks for the
scope, the agents, and whether to add routing hooks. The hooks question appears
when a selected agent supports hooks (Claude Code or Codex), also when you pass
`--scope` or `--harness`; `--routing` or `--yes` answers it. The `install`
command asks the same question. For an explicit noninteractive setup:

```sh
npx --yes delegation-layer setup --scope global --harness claude,codex --routing default --yes
```

`--yes` accepts defaults; noninteractive routing defaults to `skill-only` unless
`--routing default` is explicit. `--force` replaces skill content only. Neither
option overwrites an existing CLI or grants native hook trust. The plugin is
not required for setup.

Setup validates skill/routing targets before installation, selects an installed
Delegate, installs an absent bundle at the exact npm package version, runs
[passive doctor observations](../skills/agent-integration/references/command-reference.md#doctor),
then refreshes and writes skill/routing state through the existing installers.
The matching CLI release must exist; setup never falls back to latest. Current
main support does not prove that the published npm package includes setup or
that its matching CLI release is available.

If setup cannot install the CLI, `installer_setup_failed` means shell launch
was not confirmed. Check the package and destination. `installer_launch_failed`
means the shell could not start. Check `sh` and its permissions. For
`installer_exit`, read the preceding installer output and check for files
already installed before retrying. Keep existing files intact.

CLI selection uses `--install-dir ABS`, then `DELEGATION_LAYER_INSTALL_DIR`, then
`delegate` on PATH, then `$HOME/.local/bin/delegate`. An explicit directory wins
even when PATH selects another installation. Broken selected installations,
partial bundles, or an unsupported/malformed doctor response stop setup; repair
or upgrade using the original installation method, or select an empty directory.
Setup does not replace existing CLI files.

Optional `--provider ID --cwd ABS` adds static provider checks. `--model`,
`--effort` and `--review-target` require that pair. Harness selection does not
select a provider. Provider authentication remains unknown; setup does not log
in, repair accounts or execute a provider turn.

Doctor runs in the foreground until it closes; setup has no hard wall-clock
termination deadline. Setup can install CLI, skill and routing files; doctor
itself writes no state and launches no provider, worker or supervisor. A stopped
setup reports completed and remaining steps without global rollback. Rerun to
reuse matching state or inspect reported conflicts. Cancellation exits 0 without
completion. Invalid arguments exit 2. An empty doctor response with exit 2 also
returns setup exit 2: check provider options, or upgrade through the original
installer if doctor is unsupported. Malformed/incompatible reports and valid
blocked doctor reports return setup exit 1. No skill/routing writes start in
these cases; any already completed CLI installation is reported and retained.
An installed-pair handoff can produce doctor exit 2 with issue
`supervisor_installation_differs`, even when the new CLI is supported. Follow
that issue's printed `next_step` from the same persistent user context and state
root; setup does not perform the handoff. Rerun setup after doctor exits 0.
Other blocked/failed setup exits 1; completed setup exits 0 with manual actions
still explicit.

### After setup completes

A successful setup prints the installed CLI, its PATH state, the skills and
routing it applied, and numbered steps. Anything that needs your attention, such
as a scheduler database issue or a skill without automatic updates, is listed
too. Run the printed `delegate doctor --json` command for all observations. A
setup that stops prints every observation it made before the error.

- **PATH.** When agents would not find the selected `delegate`, setup prints one
  command for the open terminal and one that adds the same line to your startup
  file. It prints them for zsh, bash and fish, and names the directory for other
  shells. The choice follows `$SHELL`, your login shell, which can differ from
  the shell that is open. On Linux, the bash command adds the line to `~/.bashrc`
  and to the file that login shells such as SSH sessions read. Setup never edits
  a startup file. The directory goes first on PATH, so every program in it takes
  precedence. Running the second command again only repeats a harmless line.
- **Another `delegate` first on PATH.** Agents use the one that PATH finds
  first. Keep it by rerunning setup without `--install-dir` and
  `DELEGATION_LAYER_INSTALL_DIR`, or put the new directory first.
- **Check.** Open a new terminal, confirm that `command -v delegate` prints the
  selected path, and start your agent from there. If it does not, make sure that
  your shell can read the startup file, and that no later line in it changes
  PATH. A shell can skip an unreadable file without an error. Setup cannot tell
  whether an agent started from a desktop launcher sees the same PATH. Codex
  keeps a background server that can hold the old PATH. If Codex still does not
  find `delegate`, run `codex app-server daemon restart` in the new terminal.
  This can interrupt running Codex work.
- **Hooks.** Codex skips new or changed hooks until you trust them. It asks when
  it starts, or you can run `/hooks`.
- **Codex approval.** Depending on your Codex settings, Codex may ask before it
  runs Delegate. If it blocks the command, follow the
  [Codex lead guide](../skills/agent-integration/examples/codex-lead.md).

The last line is a prompt to paste into your agent. It names no agent CLI for
the task, so Delegate takes the first installed one that passes its static
checks, in provider ID order. Those checks do not cover sign-in. If the task
stops for authentication, sign in to that CLI, or name another one in the
prompt. With `--provider` and `--cwd`, setup prints a read-only first-task
recipe instead. It uses the selected absolute CLI and workspace and covers brief
preparation, dispatch, status, collect, cancellation and evidence checks. Setup
launches no task, and it does not verify skill loading, hooks or provider login.
See [getting started](getting-started.md).

## Plugin for Codex or Claude Code

The plugin supplies the skill, routing context, and a trusted startup hook
that installs the Delegate release bundle when the CLI is
missing.

Codex:

```sh
codex plugin marketplace add hishamkaram/delegation-layer
codex plugin add delegation-layer@delegation-layer
```

Claude Code:

```sh
claude plugin marketplace add hishamkaram/delegation-layer
claude plugin install delegation-layer@delegation-layer
```

Start a new harness session. Review and trust the hooks when prompted.
In Codex, use the startup review or `/hooks`; enabling a plugin alone does
not trust its hooks. If startup reports a directory missing from `PATH`,
add the reported directory and start a new session.

The bootstrap installs Delegate and its bundled supervisor. Provider setup
remains native; use the [provider guide](providers.md) for setup links.

## Agent Skill only

From the project where the skill should be available:

```sh
npx --yes skills add hishamkaram/delegation-layer --skill agent-integration delegate-upgrade
```

Select `agent-integration` and `delegate-upgrade`; this repository also has
maintainer skills. Either skill supports a standalone selection; integration-only
installs retain the bundled upgrade workflow.
Add `--global` for all projects or `--agent codex` to select a harness.
The current upstream [Skills CLI](https://github.com/vercel-labs/skills#readme)
requires Node.js 22.20 or later.

The Delegate package also offers a guided installer (Node.js 18 or later):

```sh
npx --yes delegation-layer install
```

Its interactive defaults are global scope and routing hooks for Claude/Codex.
Choose skill-only to omit hooks. For explicit noninteractive installation:

```sh
npx --yes delegation-layer install --scope project --harness universal --yes
```

Noninteractive installation remains skill-only unless `--routing default`
is supplied. For installer-managed global Claude/Codex hooks:

```sh
npx --yes delegation-layer install --scope global --harness claude,codex --routing default --yes
```

Skill installation installs guidance. Install the CLI below separately.
See [routing activation, status, and removal](agent-routing.md).

## CLI installation

Supplied release builds support Darwin and Linux on amd64 and arm64.
Choose one method:

```sh
curl -fsSL https://raw.githubusercontent.com/hishamkaram/delegation-layer/main/install.sh | sh
```

```sh
brew install hishamkaram/tap/delegation-layer
```

```sh
npx --yes delegation-layer install-cli
```

For a global npm launcher, use `npm install -g delegation-layer`. Keep the npm
prefix on PATH and check `command -v delegate` for an older executable earlier
on PATH. The launcher selects a per-user runtime on first active use. Its
first invocation needs access to the matching release archive, including
when the command only reads status.

The npm installer also runs through `pnpm dlx delegation-layer install-cli`
or `bunx --bun delegation-layer install-cli`. npm-based installation needs
Node.js 18 or later; Homebrew needs Homebrew, and the shell installer needs
its standard download/archive utilities. Go is only needed for source builds.

The shell installer and `install-cli` install Delegate and its supervisor into
`$HOME/.local/bin` by default. Set `DELEGATION_LAYER_INSTALL_DIR` for a
different destination.
Keep that directory on the harness process's `PATH`. Delegate starts its
private supervisor automatically. If interrupted by HUP, INT or TERM, the shell
installer exits with status 129, 130 or 143 and cleans its own temporary and
staging directories. Interruption does not roll back files already installed.

Verify the installed CLI:

```sh
delegate --help
delegate providers --json
```

The provider catalog describes compiled support. A task still needs the
selected provider's native runtime and login.

For a source build of current main, follow
[Development setup](contributing.md#development-setup). It owns the compiler,
repository tools, colocated binaries and supervisor prerequisites.

## Remote-task setup

Install Delegate and the selected provider on the destination too. The origin
plugin does not prepare that machine, copy provider accounts or configure host
services. Follow [destination preparation and SSH trust](remote-delegation.md#prepare-a-destination)
before dispatch; local installation alone does not establish remote readiness.

## Recurring-task setup

Follow the [scheduler walkthrough](getting-started.md#recurring-tasks) to start
`delegate scheduler serve` yourself in an independent user terminal or tmux
pane, save a definition and inspect a real result. Ordinary agent and manual
commands omit `--root` and share the CLI's OS-default store across project
directories. Explicit user-started `serve` initializes absent base and scheduler
storage and can become ready before the first definition; `schedule create`
can also initialize absent storage. Compatibility `scheduler run` requires
existing storage. For intentional custom or historical roots, preserve the
[exact explicit root](cli-reference.md#advanced-explicit-and-historical-roots).
Existing compatible definitions and ordinary task state are retained;
incompatible or unsafe storage is refused. See [storage rules](architecture.md#scheduler-storage).

Check installed help: prefer `scheduler serve` when available, or use the
walkthrough's foreground `scheduler run` path for older builds. Use colocated
`delegate`/`delegate-run` from the same build, without `--runner`, in the intended
native user context with the selected provider CLI, login and saved workspace
available. This scheduler workflow does not install or register an OS service. Advanced
[legacy OS hosting](cli-reference.md#optional-legacy-os-hosting) remains optional.

## Gateway connection

To make this device available through a trusted self-hosted Gateway, follow
[Gateway connection](gateway-connect.md). `delegate gateway connect` enrolls the
device and installs/starts its per-user connector service by default;
`--foreground` instead runs in the current terminal. This explicit Gateway
feature does not install a scheduler service or change ordinary SSH/TUI use.
Approve an existing ancestor once for project routing; whole OS temporary scopes
are discovered automatically. Connection/approval save no provider, model,
effort, permission or budget ceiling. Native owns those task choices. Each
new task requires an explicit positive budget duration or `unlimited`. New scope selection needs no manual project/temp aliases. Local,
Scheduler, SSH and TUI use the same explicit task-budget contract.

## Updates

**Decide what should happen to unfinished work before updating.** The default
is to cancel running and queued tasks in the participating roots. Completed
results survive. Restoring an old release cannot undo a cancellation.

| Goal | Command |
| --- | --- |
| Keep the default and apply a shell update | `delegate upgrade` |
| Let tasks finish on future upgrades | `delegate upgrade --set-default wait` |
| Choose before each upgrade | `delegate upgrade --set-default ask` |
| Manage tasks yourself | `delegate upgrade --set-default manual` |
| Restore the automatic default | `delegate upgrade --set-default cancel` |
| Inspect without starting an upgrade | `delegate upgrade --status --json` |

Run the usual `brew upgrade hishamkaram/tap/delegation-layer` or
`npm update -g delegation-layer` for that installation. Bulk updates follow
the same path when they change the selected package. `brew update` alone
refreshes package metadata. For a direct installer, use the original
installation command and destination. The create-only setup command will
never replace an existing installation.

A package manager finishing means the package is available. A compatible
running scheduler or connector checks for a newer package once per minute.
Without a running host, the next active command, such as `dispatch`, checks
before starting work. This also works without npm lifecycle scripts.
`version`, help and status do not trigger activation. `delegate tui` and
`delegate attach` do not either: they open the release in use, and the
workbench mentions a newer one when you leave it. With an existing
global npm runtime, `delegate version` reports the active runtime. After
`npm update -g` it can still show the previous release until activation.
To activate a package now, run `delegate upgrade`. It uses the selected
package on Homebrew or npm and looks up the latest release for a managed
shell install.

For a one-time override use `delegate upgrade --tasks=wait` or
`delegate upgrade --ask`. A background check cannot answer a prompt.
Return to a terminal for `--ask`. In manual mode, finish or cancel tasks
yourself and run `delegate upgrade --continue`. See
[installation upgrades](cli-reference.md#installation-upgrades) for exit
codes, interruption and legacy recovery.

On first transition from older releases, use the original installer.
An incompatible host or missing predecessor can block adoption. A removed
Homebrew keg, a different npm prefix or an unrelated root binding cannot be
treated as proof of the old installation. Keep the original root and follow
the reported recovery action. Do not delete task records or switch channels.

For agent-led CLI updates and recovery, use the
[delegate-upgrade skill](../skills/delegate-upgrade/SKILL.md). Standard guided
installation and plugins include it alongside `agent-integration`; an explicit
single-skill install retains a bundled copy of the same upgrade procedure.
Broken selected installations and dangling Delegate links stop bootstrap before
any installer writes. Recover through the original installation mechanism.

A successful activation can refresh unchanged, registered global Delegate
skill documents. Local edits, unregistered copies, project files, hooks,
permissions and trust settings stay under their existing owners. Read
`integrations` for pending actions. Use the host plugin manager for plugins,
`npx skills update` for a standard Skills install or the original guided
installer for a reviewed refresh. `--force` authorizes replacing files.
A pending integration does not undo a working runtime.

The guided installer registers a global skill when it creates the skill in a
default location without `--force`. Its update receipt is stored in
`~/.local/share/delegation-layer/integrations`. A later successful install from
a published package, with or without `--force`, updates the receipt of a
registered skill, so later upgrades can refresh it. It also removes unchanged
files that the earlier release installed and the new release dropped. Your own
and changed files stay, and the installer names them: move them out of the
skill directory to let upgrades continue. Any other skill stays unregistered.
To register one, move its directory away and install without `--force`. If the
installer reports another pending cause, review the skill and the receipt that
it names.

On macOS, run the upgrade in the GUI login session. The runtime keeps that
session. Providers that need the login Keychain can fail authentication in
an SSH session. Verify actual task results
through such a provider, for example `claude:print`, not only through one that
uses file credentials. See
[macOS login session](cli-reference.md#macos-login-session).
Restart the harness and review changed hooks as required.

Compatible registered connectors participate in the automatic update.
For a legacy profile requiring explicit migration, inspect its preview first.
Run the second command only after accepting the policy removal.

```sh
delegate gateway upgrade --preview --json
delegate gateway upgrade --accept-execution-policy-removal --json
```

Keep its original profile/root selection. This removes obsolete saved execution
policy through the SDK migration owner and uses the existing Native supervisor
and OS service owners for the installed-source handoff. It can finish the exact
retained, prepared Native handoff using
the current installed pair; a separate manual `ensure-owner` prerequisite is
not part of this Gateway workflow. Native also completes the current inspection
routing, and the upgrade verifies admission readiness before committing the
profile or restarting the connector. It preserves device registration,
credentials/generation, original root, disabled approvals and
revisions, pins and history. Preview performs no Native/service command and
cannot prove prerequisites. Pending/blocked responses require their reported
next action; no replacement root, copied binary, tmux setup or repeat login is
part of recovery. See the [Gateway upgrade guide](gateway-connect.md#native-root-and-profile).
On macOS this command performs its finite maintenance invocation in the existing
user GUI session automatically and preserves the connector's validated PATH.
Same-user SSH needs no extra terminal or tmux setup. A missing GUI login remains
an explicit prerequisite; provider authentication stays with the provider.

Keep existing task state. Removing an old Homebrew keg must not require retaining
its executables: if an update already removed them, the current installation can
drain and hand over a compatible live private supervisor through
`delegate supervisor ensure-owner --json`. Admitted work keeps running while new
private admissions are fenced. Follow the exact pending/blocker guidance in
[supervisor recovery](cli-reference.md#supervisor-recovery); keeping an
old keg or downgrading a migrated scheduler database is not the recovery path.
For an explicit migration response, follow
[result handling](../skills/agent-integration/references/result-handling.md#task-creation);
general supervisor administration is in the [CLI reference](cli-reference.md#supervisor-recovery).

A retained drain can recover its stopped predecessor once when the exact saved
installed pair, stopped identity, restore sources and daemon custody are proven.
An accepted Start with unknown birth, changed boot or closed child cannot be
replayed. Follow `stop_and_report` and retain the OP; never reset task state.
Older binaries refuse a populated predecessor Start receipt. See the same
[upgrade contract](cli-reference.md#installation-upgrades) before selecting an
older build against that root.

The migration journal also retains clean shutdown acknowledgement separately
from confirmed daemon exit, including in completed history. Older strict readers
refuse that populated field. Keep a compatible build; never remove migration
history or clear an acknowledged shutdown to attempt a downgrade. See the same
upgrade contract for pending and fault handling.

On eligible macOS roots a managed upgrade records
[restart evidence](connector-contract.md#macos-restart-checks) automatically.
If the original root still reports a mismatch, follow
[the reported action](troubleshooting.md#gateway-root-context-no-longer-matches).
Only after a completed handoff can you use the explicit
[root context repair](cli-reference.md#root-context-repair). It preserves the
saved connector registration, profile, credentials and task history; it is a
one-way root-feature cutover. It does not move or adopt another root.
