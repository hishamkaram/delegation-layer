import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { packageRoot } from "../fixture/package.mjs";

const load = (path) => import(pathToFileURL(join(packageRoot, "scripts/installer", path)));
export const { pathCommands } = await load("shellpath/commands.mjs");
export const { bashLoginFile } = await load("shellpath/startup.mjs");
export const { shellWord } = await load("shell.mjs");
