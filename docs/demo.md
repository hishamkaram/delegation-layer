# Delegate work from your AI client

[Open the demo video](assets/delegation-layer-demo.mp4).

[![Delegation Layer and Gateway video poster](assets/delegation-layer-hero.jpg)](assets/delegation-layer-demo.mp4)

A configured, authorized MCP-compatible client can request work through
[Delegation Gateway](https://github.com/hishamkaram/delegation-layer-gateway).
Native Delegate supervises the installed agent CLI on the selected machine,
then exposes inspectable result evidence for collection. Use one machine or work across prepared devices running
macOS or Linux.

## Request, execution, result

The Gateway example uses Claude as the client and Codex as the installed CLI.
A bounded, read-only task reviews a public demo launch plan, with an explicit
90-second execution budget and Native's model and effort defaults. Its result
returns to the client where the request began.

Waits are shortened in the edit. The film's duration is not end-to-end task
latency. Motion graphics illustrate the product; genuine client footage supplies
the task evidence. Large captions accompanying the recording summarize the request and
returned review; they are editorial annotations, not replacement client output.
Expand the player to inspect the complete client text. Browser chrome, control
banners and private chat history stay outside the frame.

An accepted result and confirmed execution closure are separate facts. Execution
evidence does not independently verify the AI recommendation; review it before
acting.

## Teams and schedules: configuration example

The segment labelled **Configuration example** illustrates a saved Team and a
paused schedule definition. It shows configuration, not a recurring execution:
no scheduler host, due occurrence or scheduled result is shown.

[Teams](teams.md) save specialist Roles and execution defaults. The allocating
lead selects a Member for each assignment. Roles do not execute a workflow or
grant permissions.

[Schedules](getting-started.md#recurring-tasks) support recurring leader tasks.
Saving a definition does not start the scheduler. Inspect an actual occurrence
and collect its result to establish what ran; scheduler readiness alone does not
prove success.

## Try one task

[Install Delegate](installation.md), [connect the device to Gateway](gateway-connect.md),
and configure an authorized MCP-compatible client. Install and authenticate the
selected [provider CLI](providers.md) on the executing machine. Client
compatibility and provider readiness depend on that setup.

> On mac-home, ask Codex to review /absolute/path/to/launch-plan.md read-only,
> with a 90-second budget. Return the biggest risk and a safer three-step plan.
> Collect the result and confirm execution closure.

Claude and Codex illustrate one combination; they do not define the only client
or provider choice. For a lead-agent or manual CLI path, use the
[read-only task example](../skills/agent-integration/examples/read-only-task.md).
