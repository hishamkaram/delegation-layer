import assert from "node:assert/strict";
import { chmod, mkdir, mkdtemp, readFile, readdir, realpath, rm, stat, symlink, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fixtureChildren } from "../fixture/children.mjs";
import { installerPath as installer } from "../fixture/paths.mjs";
import { readJSON } from "../fixture/json.mjs";
import { testPickerState } from "../picker/state.mjs";
import { testTerminalCleanup } from "../picker/cleanup.mjs";
import { testInteractiveOptions } from "../picker/install.mjs";
import { testRoutingRules } from "./rules.mjs";
import { testStageCustody } from "./custody.mjs";
import { testStoreFailures } from "./store.mjs";
import { testLazyHomeResolution } from "./home.mjs";
import { testHooks, testUnusualHookPath } from "./hooks.mjs";
import { testRollback } from "./rollback.mjs";
import { testPaths } from "./paths.mjs";

const { runChild, cleanup } = fixtureChildren();
const root = await realpath(await mkdtemp(join(tmpdir(), "delegate routing 'test-")));
const home = join(root, "home");
const project = join(root, "project");
const environment = { ...process.env, DELEGATION_LAYER_HOME: home, CLAUDE_CONFIG_DIR: "", CODEX_HOME: "" };
function run(args, extra = {}) {
  return runChild(process.execPath, [installer, ...args], { cwd: project, env: { ...environment, ...extra }, encoding: "utf8" });
}
function success(result) { assert.equal(result.status, 0, result.stderr); return result; }
const install = ["install", "--scope", "global", "--harness", "claude,codex", "--yes", "--routing", "default"];
const configPath = join(home, ".claude", "settings.json");
const codexPath = join(home, ".codex", "hooks.json");

try {
  testRoutingRules(root);
  testPickerState();
  await testTerminalCleanup();
  await testStoreFailures(root);
  await testStageCustody(root);
  await mkdir(join(home, ".claude"), { recursive: true });
  await mkdir(project);
  await testLazyHomeResolution(project, root);
  await testInteractiveOptions(root);

  const existing = { unrelated: { keep: true }, hooks: { SessionStart: [{ matcher: "startup", hooks: [{ type: "command", command: "echo user-hook" }] }], Stop: [{ hooks: [{ type: "command", command: "echo stop" }] }] } };
  const original = JSON.stringify(existing);
  await writeFile(configPath, original);
  await chmod(configPath, 0o640);
  const result = success(run(install));
  assert.match(result.stdout, /Activation not verified/);
  assert.match(result.stdout, /trust.*\/hooks/);
  const config = await readJSON(configPath);
  assert.equal((await stat(configPath)).mode & 0o777, 0o640);
  assert.equal((await stat(codexPath)).mode & 0o777, 0o600);
  assert.deepEqual(config.unrelated, existing.unrelated);
  assert.deepEqual(config.hooks.Stop, existing.hooks.Stop);
  assert.deepEqual(config.hooks.SessionStart[0], existing.hooks.SessionStart[0]);
  assert.equal(config.hooks.SessionStart.length, 2);
  assert.equal(config.hooks.SubagentStart.length, 1);
  const configured = await readFile(configPath, "utf8");
  const helper = join(home, ".claude/skills/agent-integration/scripts/delegate-routing-context.sh");
  await rm(helper);
  assert.match(success(run(["routing", "status", "--harness", "claude"])).stdout, /incomplete/);
  success(run([...install, "--force"]));
  success(run(install));
  assert.equal(await readFile(configPath, "utf8"), configured, "reinstall must not duplicate or rewrite hooks");
  const backups = (await readdir(dirname(configPath))).filter((name) => name.includes("backup"));
  assert.equal(backups.length, 1);
  assert.equal(await readFile(join(dirname(configPath), backups[0]), "utf8"), original);
  await testHooks({ config, helper, runChild, success });
  const codexHelper = join(home, ".agents/skills/agent-integration/scripts/delegate-routing-context.sh");
  await testHooks({ config: await readJSON(codexPath), helper: codexHelper, runChild, success });
  await testUnusualHookPath({ helper, root, runChild, success });
  success(run(["install", "--scope", "global", "--harness", "claude", "--routing", "skill-only"]));
  assert.equal(await readFile(configPath, "utf8"), configured);
  assert.match(success(run(["routing", "status"])).stdout, /configured/);
  success(run(["routing", "disable"]));
  assert.deepEqual(await readJSON(configPath), existing);
  assert.deepEqual(await readJSON(codexPath), { hooks: {} });
  success(run(["routing", "disable"]));
  assert.match(success(run(["routing", "status"])).stdout, /not-configured/);
  success(run(install));
  await writeFile(codexPath, "{ invalid JSON");
  const before = await readFile(configPath, "utf8");
  assert.notEqual(run(["routing", "disable"]).status, 0);
  assert.equal(await readFile(configPath, "utf8"), before, "all configurations must validate before mutation");
  assert.notEqual(run([...install, "--force"]).status, 0, "force must not override malformed settings");
  await writeFile(codexPath, JSON.stringify({ hooks: { SessionStart: "invalid" } }));
  assert.notEqual(run(install).status, 0);
  await rm(codexPath);
  await symlink(configPath, codexPath);
  assert.notEqual(run(install).status, 0);
  await rm(codexPath);
  await testRollback(root, run, install);
  await testPaths({ root, project, run, install, success });
  console.log("Routing installer checks passed (merge, capture, disable, rollback, paths, package hooks).");
} finally {
  await cleanup(root, "routing");
}
