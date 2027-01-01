# Delegation Layer

**Delegate the work. Keep control.**

Delegation Layer provides `delegate`, an open-source CLI that supervises tasks
run by installed AI agents such as Claude Code, Codex and OpenCode. Plan, review,
code and schedule work on your own Mac or Linux machines. Set a time budget,
track progress, request cancellation and collect saved results.

Start from your lead agent or terminal, or connect a configured, authorized
Model Context Protocol (MCP) client through
[Delegation Gateway](https://github.com/hishamkaram/delegation-layer-gateway).
Your AI app sends the task to your chosen agent and collects the result back in
the same conversation. Use one machine or several; you manage the installed
agents, their accounts and settings.

**[Get started](#get-started)**
· [Watch the 45-second demo](#demo)
· [Supported providers](docs/providers.md)
· [Documentation](docs/README.md)

<p align="center">
  <img src="docs/assets/overview/banner.png" alt="Delegation Layer and Gateway: delegate the work, keep control. Plan, review and schedule with your installed agents on Mac or Linux." width="1400">
</p>

## From request to result

1. **Choose the task.** In your configured AI client, select the device,
   directory, installed provider, permissions and explicit budget.
2. **Run under supervision.** Gateway routes the request; Delegate owns
   admission, execution oversight and result evidence on the selected machine.
3. **Collect and review.** Get the accepted result back in your client. Check
   execution closure separately. Accepted evidence does not certify the AI
   recommendation's correctness.

For example, use Claude as the configured MCP client and Codex as the installed
agent CLI:

> On mac-home, ask Codex to review /absolute/path/to/launch-plan.md read-only,
> with a 90-second budget. Return the biggest risk and a safer three-step plan.
> Collect the result and confirm execution closure.

Claude and Codex are examples. See [providers](docs/providers.md) for other
supported CLI profiles and their native requirements.

### Planning, review and recurring work

- **Reuse specialists:** [Teams](docs/teams.md) save Roles and execution defaults.
  The lead selects a Member for each assignment; Teams do not execute a workflow.
- **Repeat bounded work:** [Schedules](docs/getting-started.md#recurring-tasks)
  support recurring leader tasks on a prepared Mac or Linux host, including a
  VPS. Saving a definition does not start the scheduler or prove a run succeeded.
- **Keep oversight:** inspect tasks, request cancellation and collect results
  through the CLI or [terminal workbench](docs/terminal-workbench.md). Uncertain
  closure can hold later occurrences of the same schedule.

## Demo

https://github.com/user-attachments/assets/dc40dd7a-3bbf-4961-aae9-171eb1cf3d2c

[Download video](docs/assets/demo/video.mp4) · [Demo guide](docs/demo.md)

**In the demo:** Claude requests a read-only Codex review through Gateway. The
task runs on the selected Mac, and the review returns to the same chat. Waiting
is shortened; the Team and paused schedule are configuration examples.

## Get started

Choose your entry path:

| Start from | First step |
| --- | --- |
| An MCP-compatible AI client | [Connect a device to Gateway](docs/gateway-connect.md), configure the client using the [Gateway guide](https://github.com/hishamkaram/delegation-layer-gateway), then explicitly select the device and directory. |
| Your lead agent or CLI | Install the integration below, then [ask naturally](#ask-naturally) or run the [read-only CLI example](skills/agent-integration/examples/read-only-task.md). |

Install Delegate and authenticate your selected provider for either entry path.
For an MCP client, also set up Gateway and verify client compatibility.
Review the provider's [permissions](docs/security.md).

For a standalone installation, use guided setup (Node.js 18 or later):

```sh
npx --yes delegation-layer setup
```

Choose global scope for use across projects. Setup installs a missing CLI bundle,
checks passive readiness, and installs the selected skill and routing integration.
Follow the printed PATH, restart and hook-trust steps yourself. It ends with a
first-task prompt or example; it does not launch a provider task.

These docs describe current main; published npm and CLI releases can lag.
Setup needs a matching CLI release when installing an absent bundle. See
[installation](docs/installation.md) for availability, the integrated Codex/Claude
plugin route, and advanced installation options.

For a keyboard interface, run `delegate tui` in a terminal. It uses the same
execution root and operation owners as the CLI; browsing starts no task or
scheduler. See the [workbench guide](docs/terminal-workbench.md) for controls,
dated history and safe shutdown.

## What it provides

| Capability | Benefit | Status | Reference |
| --- | --- | --- | --- |
| Terminal workbench | Browse Tasks, Teams, Schedules and System; review explicit actions before submitting them. | Available | [TUI guide](docs/terminal-workbench.md) |
| Supervised agent tasks | Track one supervised turn through a provider-neutral interface. | Available | [Task commands](skills/agent-integration/references/command-reference.md) |
| Budgets and cancellation | Choose a finite or unlimited execution budget, opt into output-silence limits and request an explicit stop. | Available | [Result handling](skills/agent-integration/references/result-handling.md) |
| Durable results | Passively wait for several tasks and collect validated evidence after each turn ends. | Available | [Results](skills/agent-integration/references/result-handling.md) |
| Exact-session continuation | Follow up in the recorded provider conversation. | Available | [Continuation](skills/agent-integration/references/continuation.md) |
| Native clarification | Answer questions and steer supported active turns. | Available | [Interaction](skills/agent-integration/references/interaction.md) |
| Task state and question alerts | See in one word what a task is doing, and get a desktop alert when it asks you something. | Available | [Task state](skills/agent-integration/references/result-handling.md#task-control-response) · [Alerts](skills/agent-integration/references/interaction.md#question-alerts) |
| Live conversation | Follow what a task says, does and asks, answer and guide it, leave and come back, and continue it once it has ended: in the terminal with `delegate attach` or beside the task list of `delegate tui`, or from any app over one JSON connection. Questions and guidance need an interactive task; a script that nobody watches should [turn them off](skills/agent-integration/references/interaction.md#when-nobody-will-answer). | Available; output of every provider in a common form | [Live tasks](docs/live-tasks.md) · [Attach reference](skills/agent-integration/references/attach.md) |
| Managed Git workspaces | Separate parallel writes and review captured changes before landing them. | Available | [Workspaces](skills/agent-integration/references/workspaces.md) |
| Remote tasks over SSH | Reconnect to the same task, inspect bounded logs, transfer selected files, and explicitly retire retained bytes. | Available | [Remote workflow](docs/remote-delegation.md) |
| Recurring background tasks | Run immutable schedules with health, optional failure hooks and bounded opt-in quota holds. | Available | [Schedule reliability](skills/agent-integration/references/command-reference.md#schedule-reliability) |
| Optional Teams | Discover configured Teams before deciding which work to keep or assign; choose Members using saved Roles and execution defaults. | Available through the updated integration skill | [Teams](docs/teams.md) |

Each new dispatch, continuation and schedule requires an explicit `--budget`,
either a positive duration or `unlimited`. No execution duration is selected automatically.
Unlimited turns keep normal supervision and cancellation; following up after a
turn ends still uses exact-session continuation.

Fresh dispatches and continuations check CPU and memory pressure by default.
See [resource checks](skills/agent-integration/references/command-reference.md#dispatch)
for their scope and per-command overrides.

Follow the [Gateway connection guide](docs/gateway-connect.md) for supported
versions and access setup. New profiles default to unrestricted filesystem/cwd
access; existing profiles keep their saved mode. Unsupported provider permissions
refuse before launch. Integrators can use the [connector contract](docs/connector-contract.md).

## Ask naturally

Inside Claude, after installing and trusting the integration, try:

> Ask Codex to review the current changes and return confirmed issues and recommendations.

For reusable task selection, try:

> Register a project review Team with a primary Member using Codex defaults.
> Show its saved configuration, then ask that Member to review the changes,
> read-only, with a 30-minute budget.

[Teams](docs/teams.md) are optional; direct delegation needs no catalog setup.

Any agent can use the installed skill within its assignment. In this example,
the agent sends a bounded task through Delegate, tracks it, then collects
and evaluates the answer. Your provider keeps its
native account and configuration. Permissions select provider-native behavior;
see [security](https://github.com/hishamkaram/delegation-layer/blob/main/docs/security.md).

Ordinary subagents in the current harness remain available. Ask for a separate
session when you want another instance of that same CLI. Hooks supply a routing
preference; the harness and model still choose tools. See
[agent routing](https://github.com/hishamkaram/delegation-layer/blob/main/docs/agent-routing.md)
for activation and limits.

For a manual CLI task, use the packaged
[read-only example](skills/agent-integration/examples/read-only-task.md).

For another machine, follow the [remote workflow](docs/remote-delegation.md)
to prepare the destination, verify SSH trust and choose a prepared workspace or
explicit file snapshot. The destination owns supervision and outcomes; a lost
connection does not authorize another launch. Remote continuation and offline
recheck are not exposed in the current remote workflow.

Use `schedule health` for occurrence outcomes. `scheduler status` reports host
and installation readiness; a ready host alone does not prove successful runs.

For recurring work, follow the [scheduler walkthrough](docs/getting-started.md#recurring-tasks)
to start `delegate scheduler serve` in your own terminal or tmux pane, even
before saving a definition. Agents and manual commands share the CLI's default
state across projects. The walkthrough covers saving a schedule, inspecting its
first result and stopping or restarting the host.

## Updating Delegate

**By default, an upgrade cancels running and queued tasks.** To let them
finish, run `delegate upgrade --set-default wait` before updating. Use
`delegate upgrade --ask` for a one-time choice in an interactive terminal.

Use your usual Homebrew or global npm update, or `delegate upgrade` for a
managed shell installation. Compatible running hosts check for package changes.
With no host running, activation waits for the next command that starts work.
Opening `delegate tui` or `delegate attach` does not count as one.
Delegate pauses admission and restores previously active managed services.
See [installation and recovery](docs/installation.md#updates) for older builds,
manual control and the difference between a package update and activation.

## Help and contributing

See [troubleshooting](docs/troubleshooting.md),
[open an issue](https://github.com/hishamkaram/delegation-layer/issues), or read
[contributing](docs/contributing.md). For installation changes, use the
[upgrade guide](skills/delegate-upgrade/SKILL.md).

## License

[MIT](LICENSE).
