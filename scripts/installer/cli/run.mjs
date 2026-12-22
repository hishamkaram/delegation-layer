#!/usr/bin/env node

import { spawn } from "node:child_process";
import { join } from "node:path";
import { parseInstallCliArguments } from "./arguments.mjs";
import { existingPath } from "../filesystem.mjs";
import { packageVersion } from "./version.mjs";

const usageText = "Usage: delegation-layer install-cli [--version VERSION] [--install-dir ABSOLUTE_DIR]";

export async function main(argumentsList, {
  packageRoot,
  environment = process.env,
  platform = process.platform,
  spawnProcess = spawn,
  errorOutput = process.stderr,
  noReplace = false,
} = {}) {
  const parsed = parseInstallCliArguments(argumentsList, { platform });
  if (parsed.kind === "error") throw new Error(parsed.message);
  if (parsed.kind === "help") {
    errorOutput.write(`${usageText}\n`);
    return;
  }
  if (!packageRoot) throw new Error("install-cli requires a package root");

  const childEnvironment = { ...environment };
  if (parsed.options.version) {
    childEnvironment.DELEGATION_LAYER_VERSION = parsed.options.version;
  }
  if (parsed.options.installDir) {
    childEnvironment.DELEGATION_LAYER_INSTALL_DIR = parsed.options.installDir;
  }

  const installerArguments = [join(packageRoot, "install.sh")];
  if (noReplace) installerArguments.push("--publish-no-replace", process.execPath, join(packageRoot, "scripts/installer/cli/publish.mjs"));
  const checksums = join(packageRoot, "release/checksums.txt");
  if (await existingPath(checksums)) {
    const version = await packageVersion(packageRoot);
    childEnvironment.DELEGATION_LAYER_VERSION ||= version;
    if (childEnvironment.DELEGATION_LAYER_VERSION.replace(/^v/, "") === version) {
      installerArguments.push("--checksums", checksums);
    }
  }

  await new Promise((resolvePromise, reject) => {
    const child = spawnProcess("sh", installerArguments, {
      env: childEnvironment,
      stdio: "inherit",
    });
    child.on("error", reject);
    child.on("exit", (code, signal) => {
      if (code === 0) {
        resolvePromise();
        return;
      }
      reject(new Error(`CLI installer exited with ${signal ?? `status ${code}`}`));
    });
  });
}
