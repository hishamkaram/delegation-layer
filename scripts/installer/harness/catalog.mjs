import { readFileSync } from "node:fs";

const globalPaths = JSON.parse(readFileSync(new URL("../../../skills/global-paths.json", import.meta.url), "utf8"));

function freezeHarness(harness) {
  const globalPath = globalPaths[harness.name];
  if (!Array.isArray(globalPath) || globalPath.at(-1) !== "skills"
    || !globalPath.every((part) => typeof part === "string" && /^\.?[a-z]+$/.test(part))) {
    throw new Error(`Invalid global skill path for ${harness.name}`);
  }
  return Object.freeze({
    ...harness,
    projectPath: Object.freeze(harness.projectPath),
    globalPath: Object.freeze(globalPath),
    projectMarkers: Object.freeze(harness.projectMarkers.map((marker) => Object.freeze(marker))),
    globalMarkers: Object.freeze(harness.globalMarkers.map((marker) => Object.freeze(marker))),
    commands: Object.freeze(harness.commands),
  });
}

export const harnesses = Object.freeze([
  freezeHarness({
    name: "universal",
    label: "Universal Agent Skills",
    projectPath: [".agents", "skills"],
    projectMarkers: [[".agents"]],
    globalMarkers: [[".agents"]],
    commands: [],
  }),
  freezeHarness({
    name: "codex",
    label: "Codex",
    projectPath: [".agents", "skills"],
    projectMarkers: [[".agents"], [".codex"]],
    globalMarkers: [[".agents"], [".codex"]],
    commands: ["codex"],
  }),
  freezeHarness({
    name: "claude",
    label: "Claude Code",
    projectPath: [".claude", "skills"],
    projectMarkers: [[".claude"]],
    globalMarkers: [[".claude"]],
    commands: ["claude"],
  }),
  freezeHarness({
    name: "cursor",
    label: "Cursor",
    projectPath: [".cursor", "skills"],
    projectMarkers: [[".cursor"]],
    globalMarkers: [[".cursor"]],
    commands: ["cursor"],
  }),
  freezeHarness({
    name: "gemini",
    label: "Gemini CLI",
    projectPath: [".gemini", "skills"],
    projectMarkers: [[".gemini"]],
    globalMarkers: [[".gemini"]],
    commands: ["gemini"],
  }),
  freezeHarness({
    name: "opencode",
    label: "OpenCode",
    projectPath: [".opencode", "skills"],
    projectMarkers: [[".opencode"]],
    globalMarkers: [[".config", "opencode"]],
    commands: ["opencode"],
  }),
  freezeHarness({
    name: "pi",
    label: "Pi",
    projectPath: [".pi", "skills"],
    projectMarkers: [[".pi"]],
    globalMarkers: [[".pi", "agent"]],
    commands: ["pi"],
  }),
  freezeHarness({
    name: "hermes",
    label: "Hermes",
    projectPath: [".hermes", "skills"],
    projectMarkers: [[".hermes"]],
    globalMarkers: [[".hermes"]],
    commands: ["hermes"],
  }),
]);

const harnessesByName = new Map(harnesses.map((harness) => [harness.name, harness]));

export function getHarness(name) {
  return harnessesByName.get(name) ?? null;
}

export function isHarnessName(name) {
  return harnessesByName.has(name);
}
