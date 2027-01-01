import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { packageRoot } from "../fixture/package.mjs";

export const { runInstaller } = await import(pathToFileURL(join(packageRoot, "scripts/installer/application.mjs")));
export const { runSetupDoctor } = await import(pathToFileURL(join(packageRoot, "scripts/installer/setup/doctor.mjs")));
export const { parseSetupArguments } = await import(pathToFileURL(join(packageRoot, "scripts/installer/setup/arguments.mjs")));
export const { shellQuote, shellWord } = await import(pathToFileURL(join(packageRoot, "scripts/installer/shell.mjs")));
