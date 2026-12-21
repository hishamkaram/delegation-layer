import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

export const repositoryRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..", "..", "..");
export const installerArgument = process.argv[2] ?? join(repositoryRoot, "scripts", "install-agent-integration.mjs");
export const installerPath = resolve(installerArgument);
