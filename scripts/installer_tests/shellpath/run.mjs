import { mkdtemp, realpath, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { testCommands } from "./commands.mjs";
import { testStartupFile } from "./startup.mjs";
import { testTerminals } from "./terminal.mjs";

const root = await realpath(await mkdtemp(join(tmpdir(), "delegate-shellpath-test-")));
try {
  testCommands();
  await testStartupFile(root);
  const { checked, skipped } = await testTerminals(root);
  console.log(`PATH command checks passed in ${checked.join(", ")}.${skipped.length ? ` SKIPPED, not installed: ${skipped.join(", ")}.` : ""}`);
} finally {
  await rm(root, { recursive: true, force: true });
}
