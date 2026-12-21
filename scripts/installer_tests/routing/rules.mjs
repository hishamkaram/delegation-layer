import assert from "node:assert/strict";
import { join } from "node:path";
import { countRoutingEvents } from "../../installer/routing/events.mjs";
import { createRoutingPlan } from "../../installer/routing/rules.mjs";

export function testRoutingRules(root) {
  const target = join(root, "policy target ' quoted");
  const config = {
    unrelated: { keep: true },
    hooks: {
      SessionStart: [{ matcher: "startup", hooks: [{ type: "command", command: "echo user" }] }],
    },
  };
  const before = JSON.stringify(config);
  const enabled = createRoutingPlan({
    name: "claude",
    path: join(root, "settings.json"),
    target,
    before,
    config,
    mode: 0o640,
    action: "enable",
  });
  const enabledConfig = JSON.parse(enabled.after);
  assert.equal(enabled.status, "configured");
  assert.equal(countRoutingEvents(enabledConfig, target), 2);
  assert.deepEqual(enabledConfig.unrelated, config.unrelated);
  assert.deepEqual(enabledConfig.hooks.SessionStart[0], config.hooks.SessionStart[0]);
  assert.equal(JSON.stringify(config), before, "routing planning must not mutate its input");

  const repeated = createRoutingPlan({
    name: "claude",
    path: enabled.path,
    target,
    before: enabled.after,
    config: enabledConfig,
    mode: enabled.mode,
    action: "enable",
  });
  assert.equal(repeated.after, enabled.after, "enabling existing routes must preserve exact bytes");

  const incompleteConfig = {
    ...enabledConfig,
    hooks: { ...enabledConfig.hooks, SubagentStart: undefined },
  };
  delete incompleteConfig.hooks.SubagentStart;
  const incomplete = createRoutingPlan({
    name: "claude",
    path: enabled.path,
    target,
    before: JSON.stringify(incompleteConfig),
    config: incompleteConfig,
    mode: enabled.mode,
    action: "status",
    assetsPresent: false,
  });
  assert.equal(incomplete.status, "incomplete");

  const disabled = createRoutingPlan({
    name: "claude",
    path: enabled.path,
    target,
    before: enabled.after,
    config: enabledConfig,
    mode: enabled.mode,
    action: "disable",
  });
  const disabledConfig = JSON.parse(disabled.after);
  assert.equal(disabled.status, "disabled");
  assert.equal(countRoutingEvents(disabledConfig, target), 0);
  assert.deepEqual(disabledConfig.hooks.SessionStart, config.hooks.SessionStart);
}
