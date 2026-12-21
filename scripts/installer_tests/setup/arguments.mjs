import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { parseSetupArguments, shellQuote } from "./subject.mjs";

export function testArguments(root) {
  for (const args of [["--provider", "claude:print"], ["--cwd", root], ["--model", "x"], ["--version", "1.2.3"], ["--install-dir", "relative"]]) {
    assert.equal(parseSetupArguments(args).kind, "error", JSON.stringify(args));
  }
  assert.equal(shellQuote("a'b"), "'a'\\''b'");
  const shellValue = "spaces 'quotes' \"double\" ; $(false) `false` $HOME\nnext";
  const quotedShell = spawnSync("sh", ["-c", `printf '%s' ${shellQuote(shellValue)}`], { encoding: "utf8" });
  assert.ifError(quotedShell.error);
  assert.equal(quotedShell.status, 0);
  assert.equal(quotedShell.stdout, shellValue);
}
