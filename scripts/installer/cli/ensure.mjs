import { inspectSetupCli } from "./inspect.mjs";

export async function ensureSetupCli({
  installDir, environment, home, cwd, version, installCliMain,
  packageRoot, platform, errorOutput, onInstalling, onInstalled,
}) {
  let cli = await inspectSetupCli({ installDir, environment, home, cwd });
  if (cli.absent) {
    onInstalling();
    // Refresh all four absent roles immediately before the existing writer runs.
    cli = await inspectSetupCli({ installDir: cli.directory, environment, home, cwd });
    if (cli.absent) {
      try {
        await installCliMain(["--version", version, "--install-dir", cli.directory], { packageRoot, environment, platform, errorOutput, noReplace: true });
      } catch (cause) {
        throw new Error(`Could not install matching CLI release ${version}; verify that this exact release is available. No latest fallback or CLI overwrite is permitted. The installer may have published some roles; inspect ${cli.directory} before retrying or use an empty --install-dir.`, { cause });
      }
      onInstalled();
      cli = await inspectSetupCli({ installDir: cli.directory, environment, home, cwd });
    }
  }
  return cli;
}
