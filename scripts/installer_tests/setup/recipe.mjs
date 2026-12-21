import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdir, readFile, rm } from "node:fs/promises";
import { join } from "node:path";
import { shellQuote } from "./subject.mjs";
import { doctorReport, executable, installed } from "./doctor.mjs";
import { run } from "./invocation.mjs";

export async function testRecipe(fixture) {
  const provider = await fixture("provider 'quote");
  const observed = join(provider.directory, "args.json");
  const payload = doctorReport(provider.bin, { provider: { id: "claude:print", status: "static_ready", executable: "/installed/provider", authentication: "unknown", verification: "static_preflight" } });
  await installed(provider, { payload, before: `require('node:fs').writeFileSync(${JSON.stringify(observed)}, JSON.stringify(process.argv.slice(2)));` });
  const providerArgs = ["--provider", "claude:print", "--cwd", provider.cwd, "--model", "chosen", "--effort", "high"];
  const recipe = await run(provider, providerArgs);
  assert.equal(recipe.code, 0, recipe.stderr);
  const blocks = [...recipe.stdout.matchAll(/```sh\n([\s\S]*?)\n```/g)];
  assert.equal(blocks.length, 4);
  for (const [, block] of blocks) {
    const syntax = spawnSync("sh", ["-n"], { input: block, encoding: "utf8" });
    assert.ifError(syntax.error);
    assert.equal(syntax.status, 0, syntax.stderr);
  }
  assert.match(blocks[1][1], /read -r TASK$/);
  assert.doesNotMatch(blocks[1][1], / status | collect /);
  assert.deepEqual(JSON.parse(await readFile(observed, "utf8")), ["doctor", "--json", ...providerArgs]);

  const preparation = await fixture("recipe-preparation");
  const prepShims = join(preparation.directory, "shims");
  await mkdir(prepShims);
  const mktempShim = join(prepShims, "mktemp");
  await executable(mktempShim, "process.exitCode = 1;");
  const prepareBlock = blocks[0][1];
  const prepareEnvironment = { ...process.env, PATH: `${prepShims}:${process.env.PATH ?? ""}` };
  const noTemp = spawnSync("sh", ["-s"], { input: `${prepareBlock}\nprintf 'shell-survived'\n`, encoding: "utf8", env: prepareEnvironment });
  assert.ifError(noTemp.error);
  assert.equal(noTemp.status, 0, noTemp.stderr);
  assert.match(noTemp.stdout, /shell-survived/);
  assert.match(noTemp.stderr, /Could not create task files/);
  assert.deepEqual(JSON.parse(await readFile(observed, "utf8")), ["doctor", "--json", ...providerArgs], "preparation failure must not dispatch");

  const failedBriefDirectory = join(preparation.directory, "failed-brief");
  await mkdir(failedBriefDirectory);
  await executable(mktempShim, `process.stdout.write(${JSON.stringify(failedBriefDirectory)});`);
  await executable(join(prepShims, "cat"), "process.exitCode = 1;");
  const noBrief = spawnSync("sh", ["-s"], { input: `${prepareBlock}\nprintf 'shell-survived'\n`, encoding: "utf8", env: prepareEnvironment });
  assert.ifError(noBrief.error);
  assert.equal(noBrief.status, 0, noBrief.stderr);
  assert.match(noBrief.stdout, /shell-survived/);
  assert.match(noBrief.stderr, /Brief preparation failed/);
  await assert.rejects(readFile(failedBriefDirectory), { code: "ENOENT" });
  assert.deepEqual(JSON.parse(await readFile(observed, "utf8")), ["doctor", "--json", ...providerArgs], "brief failure must not dispatch");

  const unknownDirectory = join(preparation.directory, "unknown-response");
  await mkdir(unknownDirectory);
  await executable(mktempShim, `process.stdout.write(${JSON.stringify(unknownDirectory)});`);
  await rm(join(prepShims, "cat"));
  const unknownDispatch = spawnSync("sh", ["-s"], { input: prepareBlock, encoding: "utf8", env: prepareEnvironment });
  assert.ifError(unknownDispatch.error);
  assert.equal(unknownDispatch.status, 0, unknownDispatch.stderr);
  assert.match(await readFile(join(unknownDirectory, "brief"), "utf8"), /Do not edit files/);
  assert.equal(await readFile(join(unknownDirectory, "response.json"), "utf8"), JSON.stringify(payload), "retain evidence when the fixture gives no created task record");

  assert.match(recipe.stdout, /TASK_FILES="\$\(mktemp -d\)"/);
  assert.ok(recipe.stdout.includes(shellQuote(join(provider.bin, "delegate"))));
  for (const text of ["dispatch", "status", "collect", "cancel", "task_record", "evidence"]) assert.ok(recipe.stdout.includes(text), text);
}
