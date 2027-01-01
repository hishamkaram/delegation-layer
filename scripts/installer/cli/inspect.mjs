import { access, constants, realpath, stat } from "node:fs/promises";
import { join } from "node:path";
import { existingPath } from "../filesystem.mjs";
import { bundleRoles } from "./roles.mjs";
import { delegateOnPath } from "./search.mjs";
import { installationOverride, pathState, selectCli } from "./selection.mjs";

// Returns the real file behind a path that a shell can run.
async function runnableFile(path) {
  if (!(await stat(path)).isFile()) throw new Error("not a regular executable");
  await access(path, constants.X_OK);
  return realpath(path);
}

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
  const { directory, executable } = selectCli(explicitDir, pathSelection, home);
  const existing = await existingPath(executable);
  let selectedFile = null;
  if (existing) {
    try {
      selectedFile = await runnableFile(executable);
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
  const foundFile = pathSelection.executable ? await runnableFile(pathSelection.executable).catch(() => null) : null;
  return { executable, directory, absent: !existing, pathSelection, pathState: pathState(pathSelection, { foundFile, selectedFile }) };
}
