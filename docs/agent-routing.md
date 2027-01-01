# Discover Teams and route delegated work

Any agent can use `agent-integration` within its assignment. For example,
a worker asked to interpret a Delegate receipt loads the skill before
assessing it. That request gives no authority to assign work or start a task.

Load the skill before deciding whether to keep or assign substantive work,
even if you expect to do the work yourself. For automatic
selection, discover Teams passively first. An explicit Team or Member
narrows selection to that target.
The [discovery procedure](../skills/agent-integration/references/team-selection.md)
defines default preference, explicit-choice precedence and incomplete results.

The Claude and Codex plugin supplies the same routing rule through native
session and subagent hooks. Startup, resume, clear and compaction use
SessionStart. SubagentStart also tells native subagents to skip discovery
and recruitment unless their assignment authorizes work allocation. Hooks
deliver context without reading the catalog, launching work, intercepting
commands or restricting providers.

Before saying whether a task was admitted, even provisionally, load the
[integration skill](../skills/agent-integration/SKILL.md#when-to-use) and
check [task creation](../skills/agent-integration/references/result-handling.md#task-creation).
Keep the recorded selection for observation, replay and continuation. No
new Team search is needed. When work changes or context is compacted,
reload missing guidance before acting. A catalog entry or hook message
alone cannot establish that the model read the rules in time.

Native subagents remain available. A separate external session uses Delegate,
even when it has the same brand as the current harness. An explicit user choice
of another integration takes precedence. Merely discussing or configuring a
provider does not request delegation.

## Activation and status

Choose the plugin or installer-managed hooks in the canonical
[installation guide](installation.md). Inspect the selected installer scope:

```sh
npx --yes delegation-layer routing status --scope global
```

Use `--scope project` for project-local hooks. Global Claude configuration honors
`CLAUDE_CONFIG_DIR`; Codex hooks honor `CODEX_HOME`. Project hooks use
`.claude/settings.local.json` and `.codex/hooks.json`. Global hooks use the active
Claude `settings.json` and Codex `hooks.json`. The helper and rule are installed
with the skill; they need only a POSIX shell and standard local utilities, not
Node or a network connection at runtime.

**Codex requires hook trust.** Open `/hooks` in Codex, review and trust the
installed definitions, then start or resume a session. New or changed definitions
need review again. Project trust and host hook settings also apply. The installer
never grants trust or overrides a host-disabled hook. Its `configured` status
means matching entries exist, not that they ran or that the model followed them.
Check actual native hook events and tool calls for activation evidence.

Ordinary routed commands omit `--root`, allowing the CLI to resolve the same
OS-default store used by a user-started `delegate scheduler serve` from any
project directory. A workspace selects where the task runs. An explicitly
supplied or already recorded nondefault root is preserved for that work.
See [state-root selection and upgrade guidance](cli-reference.md#advanced-explicit-and-historical-roots).

After updating the integration through its normal installation path, verify the
skill and routing content the harness actually loads, including plugin caches
and any older personal skill that takes precedence. Repository changes alone
do not update an installed copy. Old `DELEGATE_ROOT` exports no longer select a
root in corrected skill commands; use the exact explicit old root to access
historical work.

Existing noninteractive installer commands and the standard `skills add` path
remain skill-only. `--routing skill-only` does not remove previously configured
hooks. The `install` command adds only the skill and hooks. Guided
[setup](installation.md#recommended-standalone-setup) also installs a missing
CLI, as do the plugin's bootstrap and the separate
[CLI installation](installation.md#cli-installation).

## Disable or recover

```sh
npx --yes delegation-layer routing disable --scope global --harness claude,codex
```

This removes only matching hooks owned by that installer location, retaining
unrelated hooks and settings. Disable project hooks separately with
`--scope project`. Plugin hooks belong to the host's plugin manager: disable or
uninstall the plugin there. Do not install both paths unless you intend to manage
both sources; the status command describes the selected installer scope only.

Settings are validated before installation writes routing entries. Each changed
configuration receives a private backup beside it, then an atomic replacement.
Concurrent installer writes are locked. If a later host update fails, earlier
updates are rolled back when their contents still match; a rollback conflict is
reported with its path rather than overwriting someone else's changes. Skill
files can remain installed after a routing failure. Malformed settings and
symlinked configuration paths are reported without rewriting them; `--force`
only authorizes replacing skill files. An interrupted installer can leave a lock;
verify no installer is running before removing the reported stale lock file.

## Other hosts and limits

Universal, Cursor, Gemini, OpenCode, Pi, and Hermes currently receive skill-only
guidance. The installer reports `unsupported-host` for automatic routing there;
it does not edit global instructions, identity files, or provider settings.

For Hermes, use the active profile's global skill directory. A project-only
skill is not sufficient for builds that discover skills from `HERMES_HOME`.
Users may configure persistent routing preferences through their host's supported
instruction mechanisms, but that is separate from verified automatic setup.

Hooks deliver guidance, not guaranteed model compliance. A correct blocked
attempt reports Delegate's error without silently substituting another
integration or claiming external work completed. Parallel work keeps each
request's response and task ID separate. A debate requires collected results
and actual challenge rounds, not just two dispatch attempts.
