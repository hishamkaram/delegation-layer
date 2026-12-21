import { realpath } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { installerArgument } from "./paths.mjs";

export const entrypoint = await realpath(installerArgument);
export const packageRoot = resolve(dirname(entrypoint), "..");
