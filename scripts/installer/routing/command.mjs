import { parseInstallArguments } from "../arguments/install.mjs";
import { parseResult, printUsage } from "../arguments/usage.mjs";
import { chooseInstallOptions } from "../harness/choose.mjs";
import { applyRouting } from "./store.mjs";
import { routingHarnesses, supportsRouting } from "./path.mjs";
import { prepareRouting } from "./prepare.mjs";
import { printRouting } from "./report.mjs";

export async function runRouting({
  argumentsList, cwd, home, resolveHome, environment, platform, input, output,
  errorOutput, report, reportError,
}) {
  const action = argumentsList[1];
  const parsed = parseInstallArguments(argumentsList.slice(2));
  const parseExit = parseResult(parsed, errorOutput, output);
  if (parseExit !== null) return parseExit;
  if (!["status", "disable"].includes(action)) {
    printUsage(errorOutput, "routing requires status or disable");
    return 2;
  }
  const options = parsed.options;
  try {
    if (options.routing || options.force) {
      throw new Error("routing status/disable do not accept --routing or --force");
    }
    const selected = await chooseInstallOptions({
      ...options,
      yes: true,
      harnessNames: options.harnessNames ?? routingHarnesses,
      cwd,
      home: home ?? resolveHome(),
      environment,
      platform,
      input,
      output,
      report,
      supportsRouting,
    });
    const plans = await prepareRouting(selected, action, { environment, platform });
    if (action === "disable") await applyRouting(plans);
    for (const plan of plans) printRouting(plan, action, report);
    return 0;
  } catch (error) {
    reportError(error);
    return 1;
  }
}
