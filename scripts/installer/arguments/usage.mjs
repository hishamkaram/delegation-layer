const usageText = "Usage:\n  delegation-layer setup [--install-dir ABSOLUTE_DIR] [--provider ID --cwd ABS] [--model MODEL] [--effort EFFORT] [--review-target TARGET] [install options]\n  delegation-layer install [--scope project|global] [--harness NAME[,NAME...]] [--yes] [--force] [--routing default|skill-only]\n  delegation-layer routing status|disable [--scope project|global] [--harness NAME[,NAME...]]\n  delegation-layer --target ABSOLUTE_SKILL_DIR [--force]\n  delegation-layer install-cli [--version VERSION] [--install-dir ABSOLUTE_DIR]";
const helpText = `${usageText}\n\nThe install command detects supported agent harnesses and installs the skill for a project or user.\nGlobal scope is the default; use --scope project for a project-local install.\nUse --harness universal when no specific harness is detected.`;

function isFailure(value) {
  return value.kind === "error";
}

export function printUsage(errorOutput, message) {
  if (message) errorOutput.write(`Error: ${message}\n`);
  errorOutput.write(`${usageText}\n`);
}

export function parseResult(parsed, errorOutput, output) {
  if (parsed.kind === "help") {
    output.write(`${helpText}\n`);
    return 0;
  }
  if (isFailure(parsed)) {
    printUsage(errorOutput, parsed.message);
    return 2;
  }
  return null;
}
