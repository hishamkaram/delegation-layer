import { spawn } from "node:child_process";
import { upgradeGuidance } from "./observations.mjs";
import { doctorOutcome } from "./outcome.mjs";

const outputLimit = 1024 * 1024;

// The foreground child owns its lifetime. Both pipes are drained to natural closure,
// including after overflow; no timeout or signal can leave an unobserved child.
export async function runSetupDoctor({ executable, providerArguments, environment, spawnProcess = spawn }) {
  const result = await new Promise((resolvePromise, reject) => {
    const child = spawnProcess(executable, ["doctor", "--json", ...providerArguments], {
      env: environment,
      stdio: ["ignore", "pipe", "pipe"],
    });
    const chunks = [];
    let size = 0;
    let overflow = false;
    let childError;
    const consume = (capture) => (chunk) => {
      const bytes = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
      const remaining = Math.max(0, outputLimit - size);
      if (capture && remaining) chunks.push(bytes.subarray(0, remaining));
      size += bytes.length;
      if (size > outputLimit) overflow = true;
    };
    child.stdout.on("data", consume(true));
    child.stderr.on("data", consume(false));
    child.stdout.on("error", (error) => { childError ??= error; });
    child.stderr.on("error", (error) => { childError ??= error; });
    child.on("error", (error) => { childError ??= error; });
    child.on("close", (code, signal) => {
      if (childError) {
        reject(new Error(`Could not run selected Delegate doctor. ${upgradeGuidance}`, { cause: childError }));
        return;
      }
      if (overflow) {
        reject(new Error("Doctor output exceeded the 1 MiB limit; child exited and output was discarded."));
        return;
      }
      resolvePromise({ code, signal, text: Buffer.concat(chunks).toString("utf8") });
    });
  });
  return doctorOutcome(result, providerArguments);
}
