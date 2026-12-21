import { parseLegacyArguments } from "../arguments/legacy.mjs";
import { parseResult } from "../arguments/usage.mjs";
import { installSkill } from "./store.mjs";

export async function runLegacy({ argumentsList, sourceDirectory, errorOutput, output, report, reportError }) {
  const parsed = parseLegacyArguments(argumentsList);
  const parseExit = parseResult(parsed, errorOutput, output);
  if (parseExit !== null) return parseExit;
  try {
    await installSkill({
      force: parsed.options.force,
      sourceDirectory,
      target: parsed.options.target,
      report,
    });
    return 0;
  } catch (error) {
    reportError(error);
    return 1;
  }
}
