import { parseInstallArguments } from "../arguments/install.mjs";
import { parseResult } from "../arguments/usage.mjs";
import { chooseInstallOptions } from "../harness/choose.mjs";
import { getHarness } from "../harness/catalog.mjs";
import { installationTargets } from "../harness/target.mjs";
import { supportsRouting } from "../routing/path.mjs";
import { applyRouting } from "../routing/store.mjs";
import { prepareRouting } from "../routing/prepare.mjs";
import { printInstalledRouting } from "../routing/report.mjs";
import { shouldEnableRouting } from "../routing/mode.mjs";
import { skillBundle } from "./inventory.mjs";
import { installSkillBundle } from "./bundle.mjs";

function harnessForInstall(name) {
  const harness = getHarness(name);
  if (!harness) throw new Error(`cannot install for unknown harness: ${name}`);
  return harness;
}

export async function runInstall({
  argumentsList, packageRoot, cwd, home, resolveHome, environment, platform, input,
  output, errorOutput, report, reportError,
}) {
  const parsed = parseInstallArguments(argumentsList.slice(1));
  const parseExit = parseResult(parsed, errorOutput, output);
  if (parseExit !== null) return parseExit;
  try {
    const selected = await chooseInstallOptions({
      ...parsed.options,
      cwd,
      home: home ?? resolveHome(),
      environment,
      platform,
      input,
      output,
      report,
      supportsRouting,
    });
    if (!selected) {
      report("Installation cancelled.");
      return 0;
    }
    const routingPlans = shouldEnableRouting(selected)
      ? await prepareRouting(selected, "enable", { environment, platform })
      : [];
    const uniqueTargets = installationTargets(selected, environment, harnessForInstall);
    report(`Installing for ${selected.scope}: ${uniqueTargets.join(", ")}`);
    await installSkillBundle(skillBundle(packageRoot, uniqueTargets), selected, { report, notify: report });
    await applyRouting(routingPlans);
    printInstalledRouting(routingPlans, selected, report);
    return 0;
  } catch (error) {
    reportError(error);
    return 1;
  }
}
