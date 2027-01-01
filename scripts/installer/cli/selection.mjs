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

// PATH decides which CLI agents run, so this is what they will find there. The
// files are resolved, because PATH can name the selected one differently, for
// example through a linked home directory.
export function pathState(pathSelection, { foundFile, selectedFile }) {
  if (pathSelection.kind === "unknown") return "unknown";
  if (pathSelection.executable === null) return "missing";
  // Shells skip what they cannot run, so this does not tell which CLI they will run.
  if (foundFile === null) return "unknown";
  return foundFile === selectedFile ? "ready" : "shadowed";
}

export function selectCli(explicitDir, pathSelection, home) {
  const pathDelegate = pathSelection.kind === "observed" ? pathSelection.executable : null;
  const directory = explicitDir ? normalizeAbsolute(explicitDir) : pathDelegate ? dirname(pathDelegate) : join(home, ".local", "bin");
  return { directory, executable: join(directory, entryRole) };
}
