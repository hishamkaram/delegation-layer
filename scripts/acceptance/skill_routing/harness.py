"""Translate one prompt and optional routing hooks into harness arguments."""

import json
import shlex


def command(harness, model, prompt, *, diagnosis=False):
    if harness == "codex":
        argv = ["codex", "exec", "--json", "--skip-git-repo-check",
                "--sandbox", "workspace-write" if diagnosis else "danger-full-access",
                "-c", 'approval_policy="never"']
        if model:
            argv += ["--model", model]
        return argv + ["-"], prompt
    if harness == "claude":
        argv = ["claude", "--print", "--verbose", "--output-format", "stream-json",
                "--max-turns", "16", "--dangerously-skip-permissions"]
        if model:
            argv += ["--model", model]
        return argv, prompt
    argv = ["hermes", "chat", "--verbose", "--max-turns", "16", "--query", prompt]
    if model:
        argv += ["--model", model]
    return argv, ""


def routing_hook_arguments(harness, workspace):
    if harness not in ("claude", "codex"):
        raise ValueError("automatic routing hooks are supported only for Claude and Codex")
    location = ".claude" if harness == "claude" else ".agents"
    script = workspace / location / "skills/agent-integration/scripts/delegate-routing-context.sh"
    commands = {event: shlex.join(["/bin/sh", str(script), event])
                for event in ("SessionStart", "SubagentStart")}
    if harness == "claude":
        hooks = {event: [{"hooks": [{"type": "command", "command": command}]}]
                 for event, command in commands.items()}
        return ["--settings", json.dumps({"hooks": hooks})]
    # Test-only, invocation-scoped trust for the reviewed candidate helper.
    # This does not prove that installation grants trust in an ordinary session.
    args = ["--dangerously-bypass-hook-trust"]
    for event, command in commands.items():
        args += ["-c", "hooks." + event + "=[{hooks=[{type=\"command\",command="
                 + json.dumps(command) + "}]}]"]
    return args


def routing_prompt(case, state_root):
    mode = case.get("root_mode", "default")
    if mode not in ("default", "explicit"):
        raise ValueError("unknown routing root mode")
    if mode == "explicit" and "@ROOT@" not in case["prompt"]:
        raise ValueError("explicit-root cases require a prompt containing @ROOT@")
    command_prefix = "delegate --root " + shlex.quote(str(state_root))
    suffix = f"\nBegin every Delegate invocation with `{command_prefix}`, before the command." if mode == "explicit" else ""
    return case["prompt"].replace("@ROOT@", str(state_root)) + suffix
