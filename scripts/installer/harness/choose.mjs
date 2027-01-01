import { detectHarnesses } from "./detection.mjs";
import { defaultHarnessNames, resolveInstallSelection } from "./selection.mjs";
import { targetFor } from "./target.mjs";
import { pickOptions } from "../picker/terminal.mjs";

function formatDetected(reasons) {
  return reasons.length > 0 ? ` (detected: ${reasons.join(", ")})` : "";
}

function printDetections(detections, report) {
  report("Detected harnesses:");
  detections.forEach(({ harness, reasons }, index) => {
    report(`  ${index + 1}. ${harness.label}${formatDetected(reasons)}`);
  });
}

export async function chooseInstallOptions({
  force,
  harnessNames,
  scope,
  yes,
  routing,
  cwd,
  home,
  environment,
  platform,
  input,
  output,
  report,
  supportsRouting,
}) {
  const detections = await detectHarnesses({ cwd, home, path: environment.PATH ?? "", platform });
  const defaults = defaultHarnessNames(detections);
  const canPrompt = Boolean(input.isTTY && output.isTTY);
  const needsPrompt = !yes && !harnessNames && !scope && canPrompt;

  if (!harnessNames && !needsPrompt) printDetections(detections, report);
  if (!canPrompt && !yes && !harnessNames && !scope) {
    report("No interactive terminal detected; using global scope and detected harnesses.");
  }

  if (needsPrompt) {
    scope = await pickOptions({
      initialValues: ["global"],
      options: [
        { value: "global", label: "Global", description: `available to your agents from ${home}` },
        { value: "project", label: "Project", description: `available to this project from ${cwd}` },
      ],
      title: "Where should the agent skill be installed?",
      input,
      output,
    });
    if (!scope) return null;
    harnessNames = await pickOptions({
      initialValues: defaults,
      multiple: true,
      options: detections.map(({ harness, reasons }) => ({
        value: harness.name,
        label: `${harness.label}${formatDetected(reasons)}`,
        description: targetFor(harness, scope, cwd, home, environment),
      })),
      title: "Which harnesses should use the skill?",
      input,
      output,
    });
    if (!harnessNames) return null;
  }

  // The flags for scope and agents do not answer whether to add hooks.
  const hookHarnesses = detections.map(({ harness }) => harness)
    .filter(({ name }) => (harnessNames ?? defaults).includes(name) && supportsRouting(name, platform));
  if (canPrompt && !yes && !routing && hookHarnesses.length > 0) {
    routing = await pickOptions({
      initialValues: ["default"],
      options: [
        {
          value: "default",
          label: "Prefer Delegate",
          description: `Install collaboration context hooks for ${hookHarnesses.map(({ label }) => label).join(" and ")}; native hook trust still applies`,
        },
        {
          value: "skill-only",
          label: "Skill only",
          description: "Install guidance without adding hooks; keep existing routing settings",
        },
      ],
      title: "How should external collaboration be routed?",
      input,
      output,
    });
    if (!routing) return null;
  }

  return resolveInstallSelection({ force, harnessNames, scope, routing, cwd, home, detections });
}
