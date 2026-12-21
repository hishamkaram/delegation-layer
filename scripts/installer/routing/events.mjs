import { join } from "node:path";
import { shellQuote } from "../shell.mjs";

export const ROUTING_EVENTS = Object.freeze(["SessionStart", "SubagentStart"]);

export function hookCommand(target, event) {
  return `/bin/sh ${shellQuote(join(target, "scripts", "delegate-routing-context.sh"))} ${event}`;
}

export function matchesCommand(hook, command) {
  return hook.type === "command" && hook.command === command;
}

export function countRoutingEvents(config, target) {
  const hooks = config.hooks ?? {};
  return ROUTING_EVENTS.filter((event) => {
    const expected = hookCommand(target, event);
    return (hooks[event] ?? []).some((group) => group.hooks.some(
      (hook) => matchesCommand(hook, expected),
    ));
  }).length;
}
