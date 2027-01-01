import { packageRoot } from "../fixture/package.mjs";
import { runInstaller } from "./subject.mjs";

export async function run(f, args = [], options = {}) {
  let stdout = "";
  let stderr = "";
  const calls = [];
  const environment = {
    ...process.env, PATH: f.bin, DELEGATION_LAYER_HOME: f.home, HOME: f.home,
    CLAUDE_CONFIG_DIR: "", CODEX_HOME: "", DELEGATION_LAYER_INSTALL_DIR: "",
    ...options.environment,
  };
  const input = options.input ?? { isTTY: false };
  const code = await runInstaller({
    argumentsList: ["setup", ...(options.defaults ? [] : ["--yes", "--harness", "claude"]), ...args], packageRoot: options.packageRoot ?? packageRoot,
    cwd: f.cwd, home: f.home, environment, platform: process.platform,
    input, output: { isTTY: Boolean(input.isTTY), write: (chunk) => { stdout += chunk; } },
    errorOutput: { write: (chunk) => { stderr += chunk; } },
    installCliMain: async (argumentsList, context) => {
      calls.push({ argumentsList, context });
      if (options.install) return options.install(argumentsList, context);
      throw new Error("Unexpected CLI install");
    },
  });
  return { code, stdout, stderr, calls };
}
