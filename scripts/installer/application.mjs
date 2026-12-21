import { join } from "node:path";
import { runSetup } from "./setup/run.mjs";
import { validateSkillSource } from "./skill/source.mjs";
import { runInstall } from "./skill/install.mjs";
import { runLegacy } from "./skill/legacy.mjs";
import { runRouting } from "./routing/command.mjs";

export async function runInstaller({
  argumentsList,
  packageRoot,
  cwd,
  home,
  resolveHome,
  environment,
  platform,
  input,
  output,
  errorOutput,
  installCliMain,
}) {
  const report = (message) => output.write(`${message}\n`);
  const reportError = (error) => {
    const message = error instanceof Error ? error.message : String(error);
    errorOutput.write(`Error: ${message}\n`);
  };
  const sourceDirectory = join(packageRoot, "skills", "agent-integration");

  if (argumentsList[0] === "setup") {
    return runSetup({ argumentsList: argumentsList.slice(1), packageRoot, sourceDirectory, cwd, home, resolveHome, environment, platform, input, output, errorOutput, installCliMain });
  }

  try {
    await validateSkillSource(sourceDirectory);
  } catch (error) {
    reportError(error);
    return 1;
  }

  if (argumentsList[0] === "install-cli") {
    try {
      await installCliMain(argumentsList.slice(1), { packageRoot, environment, platform });
      return 0;
    } catch (error) {
      reportError(error);
      return 1;
    }
  }

  if (argumentsList[0] === "routing") {
    return runRouting({ argumentsList, cwd, home, resolveHome, environment, platform, input, output, errorOutput, report, reportError });
  }
  if (argumentsList[0] === "install") {
    return runInstall({ argumentsList, packageRoot, cwd, home, resolveHome, environment, platform, input, output, errorOutput, report, reportError });
  }
  return runLegacy({ argumentsList, sourceDirectory, errorOutput, output, report, reportError });
}
