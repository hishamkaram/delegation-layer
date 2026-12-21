import { dirname, isAbsolute, join } from "node:path";
import { normalizeAbsolute } from "../paths.mjs";
import { entryRole } from "./roles.mjs";

export function installationOverride(installDir, environment) {
  const explicitDir = installDir ?? (environment.DELEGATION_LAYER_INSTALL_DIR || undefined);
  if (explicitDir !== undefined && (!explicitDir || !isAbsolute(explicitDir))) {
    throw new Error("DELEGATION_LAYER_INSTALL_DIR must be an absolute path");
  }
  return explicitDir;
}

export function selectCli(explicitDir, pathSelection, home) {
  const pathDelegate = pathSelection.kind === "observed" ? pathSelection.executable : null;
  const directory = explicitDir ? normalizeAbsolute(explicitDir) : pathDelegate ? dirname(pathDelegate) : join(home, ".local", "bin");
  const executable = join(directory, entryRole);
  return { directory, executable, pathAction: pathSelection.kind === "unknown" || pathDelegate !== executable };
}
