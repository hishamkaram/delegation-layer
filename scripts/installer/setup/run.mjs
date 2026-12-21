import { validateSkillSource } from "../skill/source.mjs";
import { parseSetupArguments } from "./arguments.mjs";
import { packageVersion } from "../cli/version.mjs";
import { ensureSetupCli } from "../cli/ensure.mjs";
import { runSetupDoctor } from "./doctor.mjs";
import { DoctorRequestRejectedError } from "./outcome.mjs";
import { requireSetupReadiness } from "./readiness.mjs";
import { printFirstTask } from "./recipe.mjs";
import { printDoctor } from "./report.mjs";
import { printSelectedCli } from "../cli/report.mjs";
import { skillBundle } from "../skill/inventory.mjs";
import { inspectSkillBundle, installSkillBundle } from "../skill/bundle.mjs";
import { installationTargets } from "../harness/target.mjs";
import { chooseInstallOptions } from "../harness/choose.mjs";
import { applyRouting } from "../routing/store.mjs";
import { prepareRouting } from "../routing/prepare.mjs";
import { printInstalledRouting } from "../routing/report.mjs";
import { shouldEnableRouting } from "../routing/mode.mjs";

const usage = "Usage: delegation-layer setup [--scope project|global] [--harness NAME[,NAME...]] [--yes] [--force] [--routing default|skill-only] [--install-dir ABS] [--provider ID --cwd ABS] [--model MODEL] [--effort EFFORT] [--review-target TARGET]";

// Setup owns only ephemeral progress. Existing CLI, skill and routing owners keep
// authority over writes; plans are refreshed after doctor before publication.
export async function runSetup(context) {
  const { argumentsList, packageRoot, sourceDirectory, cwd, environment, platform, input, output, errorOutput, installCliMain } = context;
  const report = (message) => output.write(`${message}\n`);
  const parsed = parseSetupArguments(argumentsList);
  if (parsed.kind === "help") { report(usage); return 0; }
  if (parsed.kind === "error") { errorOutput.write(`Error: ${parsed.message}\n${usage}\n`); return 2; }
  const completed = [];
  let step = "selection";
  try {
    if (!["linux", "darwin"].includes(platform)) throw new Error("setup supports Linux and macOS only");
    const home = context.home ?? context.resolveHome();
    const selected = await chooseInstallOptions({ ...parsed.options, cwd, home, environment, platform, input, output, report });
    if (!selected) { report("Setup cancelled."); return 0; }
    const targets = installationTargets(selected, environment);
    const bundle = skillBundle(packageRoot, targets);
    const inspectTargets = () => inspectSkillBundle(bundle, selected.force);
    const routingPlans = () => shouldEnableRouting(selected)
      ? prepareRouting(selected, "enable", { environment, platform }) : Promise.resolve([]);
    step = "read-only skill and routing validation";
    await validateSkillSource(sourceDirectory);
    await inspectTargets();
    await routingPlans();
    const version = await packageVersion(packageRoot);
    report(`Package: delegation-layer ${version}`);
    step = "CLI inspection";
    const cli = await ensureSetupCli({
      installDir: parsed.options.installDir, environment, home, cwd, version, installCliMain,
      packageRoot, platform, errorOutput,
      onInstalling: () => { step = "exact-version CLI installation"; },
      onInstalled: () => { completed.push("CLI installation"); },
    });
    printSelectedCli(cli, report);
    step = "doctor";
    const doctor = await runSetupDoctor({ executable: cli.executable, providerArguments: parsed.options.providerArguments, environment });
    printDoctor(doctor.report, report);
    requireSetupReadiness(doctor);
    completed.push("doctor observations");
    step = "refreshed skill and routing validation";
    await inspectTargets();
    await routingPlans();
    step = "skill installation";
    await installSkillBundle(bundle, selected.force, report);
    for (const plan of bundle) completed.push(`skill ${plan.target}`);
    step = "routing installation";
    const refreshedRouting = await routingPlans();
    await applyRouting(refreshedRouting);
    printInstalledRouting(refreshedRouting, selected, report);
    completed.push("routing selection applied");
    report("Setup completed. Skill activation remains unknown; restart or resume the harness and review native hook trust where applicable.");
    printFirstTask({ executable: cli.executable, providerArguments: parsed.options.providerArguments, report });
    return 0;
  } catch (error) {
    errorOutput.write(`Error: ${error instanceof Error ? error.message : String(error)}\n`);
    if (error instanceof DoctorRequestRejectedError) errorOutput.write(`${usage}\n`);
    report(`Setup stopped at: ${step}. Completed: ${completed.length ? completed.join("; ") : "none"}. Remaining steps were not completed; no global rollback was attempted.`);
    return error instanceof DoctorRequestRejectedError ? 2 : 1;
  }
}
