#!/usr/bin/env node

import { spawn } from "node:child_process";
import { dirname, isAbsolute, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { existingPath } from "../filesystem.mjs";
import { packageVersion } from "./version.mjs";

const source = fileURLToPath(import.meta.url);
const packageRoot = resolve(dirname(source), "../../..");

function activationOptions(args) {
  const seen = new Set();
  for (let index = 0; index < args.length; index++) {
    const argument = args[index];
    let option = argument;
    if (argument === "--root") {
      const value = args[++index];
      if (!value || !isAbsolute(value)) throw new Error("--root requires an absolute path");
    } else if (argument === "--ask" || /^--tasks=(wait|cancel|manual|ask)$/.test(argument)) {
      option = "--tasks";
    } else if (argument !== "--json") {
      throw new Error("Unsupported package activation option");
    }
    if (seen.has(option)) throw new Error(`Conflicting package activation option: ${option}`);
    seen.add(option);
  }
  return args;
}

function run(command, args, environment) {
  return new Promise((done, reject) => {
    const child = spawn(command, args, { env: environment, stdio: "inherit" });
    child.once("error", reject);
    child.once("close", (code, signal) => {
      if (code === null) reject(new Error(`Delegate stopped by ${signal}`));
      else done(code);
    });
  });
}

async function main(args) {
  const home = process.env.HOME;
  if (!home || !isAbsolute(home)) throw new Error("An absolute HOME is required for the npm installation");
  const bin = join(home, ".local/share/delegation-layer/installations/npm/bin");
  const selected = await existingPath(bin);
  if (selected && !selected.isSymbolicLink()) throw new Error(`Unexpected npm installation at ${bin}`);
  const activateOnly = args[0] === "--activate-package";
  if (!selected || activateOnly) {
    const options = activateOnly ? activationOptions(args.slice(1)) : ["--first-use", ...args];
    const status = await run("sh", [join(packageRoot, "install.sh"), "--channel", "npm", "--source", source,
      "--node", process.execPath, ...options], {
      ...process.env,
      DELEGATION_LAYER_INSTALL_DIR: bin,
      DELEGATION_LAYER_VERSION: await packageVersion(packageRoot),
    });
    // First use delegates the original request once, even if it is passive.
    if (!activateOnly || status !== 0) return status;
    if (!(await existingPath(bin))?.isSymbolicLink()) throw new Error("No npm release selected after activation");
    return 0;
  }
  // The selected CLI owns upgrade policy, including passive commands and
  // detecting newer packages when no lifecycle scripts ran.
  return run(join(bin, "delegate"), args, process.env);
}

try {
  process.exitCode = await main(process.argv.slice(2));
} catch (error) {
  process.stderr.write(`delegation-layer: ${error.message}\n`);
  process.exitCode = 1;
}
