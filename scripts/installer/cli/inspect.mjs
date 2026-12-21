import { access, constants, stat } from "node:fs/promises";
import { join } from "node:path";
import { existingPath } from "../filesystem.mjs";
import { bundleRoles } from "./roles.mjs";
import { delegateOnPath } from "./search.mjs";
import { installationOverride, selectCli } from "./selection.mjs";

export async function inspectSetupCli({ installDir, environment, home, cwd }) {
  const explicitDir = installationOverride(installDir, environment);
  let pathSelection;
  try {
    pathSelection = { kind: "observed", executable: await delegateOnPath(environment.PATH ?? "", cwd) };
  } catch (error) {
    if (!explicitDir) throw error;
    // The selected directory owns CLI selection. An unreadable advisory PATH
    // cannot invalidate it, and cannot establish which CLI the shell will use.
    pathSelection = { kind: "unknown" };
  }
  const { directory, executable, pathAction } = selectCli(explicitDir, pathSelection, home);
  const existing = await existingPath(executable);
  if (existing) {
    try {
      if (!(await stat(executable)).isFile()) throw new Error("not a regular executable");
      await access(executable, constants.X_OK);
    } catch (cause) {
      throw new Error(`Selected Delegate is unusable: ${executable}; repair it using its original installation method or choose an empty --install-dir`, { cause });
    }
  } else {
    const present = [];
    for (const role of bundleRoles) {
      if (await existingPath(join(directory, role))) present.push(role);
    }
    if (present.length) throw new Error(`Partial CLI installation in ${directory}; existing roles: ${present.join(", ")}. Choose an empty --install-dir; setup never overwrites CLI files.`);
  }
  return { executable, directory, absent: !existing, pathSelection, pathAction };
}
