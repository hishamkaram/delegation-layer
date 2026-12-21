import { validateHookConfig } from "./config.mjs";
import { ROUTING_EVENTS, hookCommand, matchesCommand } from "./events.mjs";

export function createRoutingPlan({ name, path, target, before, config, mode, action, assetsPresent = true }) {
  validateHookConfig(config, path);
  const nextConfig = { ...config };
  const hooks = { ...(config.hooks ?? {}) };
  let changed = false;
  let present = 0;

  for (const event of ROUTING_EVENTS) {
    const command = hookCommand(target, event);
    const groups = hooks[event] ?? [];
    const matches = groups.flatMap((group) => group.hooks)
      .filter((hook) => matchesCommand(hook, command));
    if (matches.length) present += 1;
    if (action === "disable") {
      if (!matches.length) continue;
      hooks[event] = groups.flatMap((group) => {
        const remaining = group.hooks.filter((hook) => !matchesCommand(hook, command));
        if (remaining.length === group.hooks.length) return [group];
        return remaining.length ? [{ ...group, hooks: remaining }] : [];
      });
      if (!hooks[event].length) delete hooks[event];
      changed = true;
    } else if (action === "enable" && !matches.length) {
      hooks[event] = [...groups, { hooks: [{ type: "command", command }] }];
      changed = true;
    }
  }

  if (!["enable", "disable", "status"].includes(action)) {
    throw new Error(`unsupported routing action: ${action}`);
  }
  if (changed) nextConfig.hooks = hooks;
  return {
    name,
    path,
    target,
    before,
    after: changed ? `${JSON.stringify(nextConfig, null, 2)}\n` : before,
    mode,
    status: action === "disable"
      ? "disabled"
      : action === "enable" || (present === ROUTING_EVENTS.length && assetsPresent)
        ? "configured"
        : present
          ? "incomplete"
          : "not-configured",
  };
}
