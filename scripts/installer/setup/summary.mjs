import { needsHookTrust } from "../routing/trust.mjs";
import { shellWord } from "../shell.mjs";
import { reachesRunningCodex } from "../shellpath/codex.mjs";

const codexLeadGuide = "https://github.com/hishamkaram/delegation-layer/blob/main/skills/agent-integration/examples/codex-lead.md";
const list = new Intl.ListFormat("en");

// Returns no lines when agents already find the selected CLI.
function pathStep({ directory, executable, pathState, pathSelection }, commands) {
  if (pathState === "ready") return [];
  if (commands.kind === "unusable") {
    return [`Choose another CLI directory. PATH cannot hold ${JSON.stringify(directory)}.`,
      "Rerun setup with --install-dir and a directory name without \":\" or control characters."];
  }
  const add = commands.kind === "commands"
    ? [`If this terminal runs ${commands.shell}:`, `  ${commands.now}`, `For new ${commands.shell} terminals:`, `  ${commands.lasting}`]
    : [`Put ${directory} first on PATH in the startup file of your shell.`];
  const check = [`Then open a new terminal and check that \`command -v delegate\` prints ${executable}.`,
    "If it does not, make sure that your shell can read that startup file, and that no later line in it changes PATH."];
  if (pathState === "missing") return ["Add Delegate to PATH.", ...add, ...check];
  const effect = `This puts every program in ${directory} first, not only delegate.`;
  if (pathState === "unknown") {
    return [`Setup could not check PATH. Run \`command -v delegate\`. If it does not print ${executable}, change PATH.`,
      effect, ...add, ...check];
  }
  return [`Choose one Delegate. PATH finds ${pathSelection.executable} first, so your agents will use that one.`,
    "To keep it, rerun setup without --install-dir and DELEGATION_LAYER_INSTALL_DIR.",
    `To use ${executable} instead, change PATH. ${effect}`, ...add, ...check,
    "An agent whose shell resets PATH can still find the other one. Only removing that installation rules this out."];
}

function routingText(plans, labels) {
  if (plans.length === 0) return "skill only; existing hook settings were not changed";
  return plans.map((plan) => plan.path
    ? `${labels.get(plan.name)} hooks ${plan.status}`
    : `${labels.get(plan.name)} has no hook support, skill only`).join("; ");
}

// Turns what setup did into the lines of a successful ending. The first task follows them.
export function completionLines({ cli, commands, skills, harnesses, routingPlans, issues, notices, providerArguments }) {
  const labels = new Map(harnesses.map(({ name, label }) => [name, label]));
  const agents = list.format(harnesses.filter(({ name }) => name !== "universal").map(({ label }) => label)) || "your agent";
  const attention = [...issues.map((issue) => `${issue.area}: ${issue.code}; ${issue.next_step}`), ...notices];
  const path = pathStep(cli, commands);
  const changesPath = path.length > 0 && commands.kind !== "unusable";
  const restart = [changesPath ? `Start ${agents} from that new terminal.` : `Restart or resume ${agents}.`];
  if (labels.has("codex")) {
    if (changesPath && !reachesRunningCodex(commands.shell)) {
      restart.push("If Codex was already running, first run `codex app-server daemon restart` there. This can interrupt running Codex work.");
    }
    restart.push(`Codex may ask for approval the first time it runs Delegate. If it blocks the command, follow ${codexLeadGuide}`);
  }
  const trust = routingPlans.some(needsHookTrust)
    ? ["In Codex, review and trust the Delegate hooks when it asks, or run /hooks. Codex skips new or changed hooks until you do."] : [];
  return [
    "Setup completed.",
    `  Skills:  ${skills.join(", ")} for ${list.format(labels.values())}`,
    `  Routing: ${routingText(routingPlans, labels)}`,
    ...(attention.length ? ["Needs your attention:", ...attention.map((line) => `  ${line}`)] : []),
    "No task was launched. Skill loading, hooks and provider login are not verified yet.",
    `Full details: ${[cli.executable, "doctor", "--json", ...providerArguments].map(shellWord).join(" ")}`,
    "",
    ...[path, restart, trust].filter(({ length }) => length)
      .flatMap(([first, ...rest], index) => [`${index + 1}. ${first}`, ...rest.map((line) => `   ${line}`)]),
    "",
  ];
}
