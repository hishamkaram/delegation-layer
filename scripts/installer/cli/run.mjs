#!/usr/bin/env node

import { spawn } from "node:child_process";
import { join } from "node:path";
import { parseInstallCliArguments } from "./arguments.mjs";
import { existingPath } from "../filesystem.mjs";
import { packageVersion } from "./version.mjs";

// Only this module constructs public shell diagnostics. Native errors remain private.
class InstallerFailure extends Error {}

export function installerFailure(cause) {
  if (cause instanceof InstallerFailure) return cause.message;
  return "installer_setup_failed. Check the installer package and destination before proceeding.";
}

function launchFailure(cause) {
  return new InstallerFailure("installer_launch_failed. Could not start sh. Check shell availability and permissions.", { cause });
}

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
    let child;
    try {
      child = spawnProcess("sh", installerArguments, {
        env: childEnvironment,
        stdio: "inherit",
      });
    } catch (cause) {
      reject(launchFailure(cause));
      return;
    }
    child.on("error", (cause) => reject(launchFailure(cause)));
    child.on("exit", (code, signal) => {
      if (code === 0) {
        resolvePromise();
        return;
      }
      const outcome = signal ? "terminated by a signal" : `exited with status ${code}`;
      reject(new InstallerFailure(`installer_exit. CLI installer ${outcome}. Review the installer output above.`));
    });
  });
}
