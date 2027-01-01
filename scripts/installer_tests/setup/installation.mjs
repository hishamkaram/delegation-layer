import { EventEmitter } from "node:events";
import { pathToFileURL } from "node:url";
import assert from "node:assert/strict";
import { readFile, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { packageRoot } from "../fixture/package.mjs";
import { installed } from "./doctor.mjs";
import { run } from "./invocation.mjs";
import { noSkill } from "./fixture.mjs";

export async function testCliInstallation(fixture) {
  const absent = await fixture("absent");
  const requestedVersion = JSON.parse(await readFile(join(packageRoot, "package.json"), "utf8")).version;
  const exact = await run(absent, ["--install-dir", absent.bin], {
    environment: { DELEGATION_LAYER_VERSION: "9.9.9" },
    install: async (args) => {
      assert.deepEqual(args, ["--version", requestedVersion, "--install-dir", absent.bin]);
      await installed(absent);
    },
  });
  assert.equal(exact.code, 0, exact.stderr);
  assert.equal(exact.calls.length, 1);
  assert.equal(exact.calls[0].context.noReplace, true, "setup must ask the CLI owner for atomic no-replace publication");
  assert.match(exact.stdout, /Selected CLI: .* \(on PATH\)/, "refresh PATH after installing into an existing PATH directory");

  const { main } = await import(pathToFileURL(join(packageRoot, "scripts/installer/cli/run.mjs")));
  for (const event of ["error", "exit"]) {
    const stage = await fixture(`installer-${event}`);
    const result = await run(stage, ["--install-dir", stage.bin], {
      install: (args, context) => main(args, {
        ...context, spawnProcess() {
          const child = new EventEmitter();
          queueMicrotask(() => {
            if (event === "error") child.emit("error", new Error("private-launch-data"));
            else child.emit("exit", 7, null);
          });
          return child;
        },
      }),
    });
    assert.equal(result.code, 1);
    assert.match(result.stderr, event === "error" ? /installer_launch_failed/ : /installer_exit.*status 7/);
    assert.doesNotMatch(result.stderr, /private-launch-data/);
    await noSkill(stage);
  }
  const failedInstall = await fixture("partial-publication");
  const failed = await run(failedInstall, ["--install-dir", failedInstall.bin], {
    install: async () => {
      await writeFile(join(failedInstall.bin, "pueue"), "published role");
      throw new Error("fixture publication failed");
    },
  });
  assert.equal(failed.code, 1);
  assert.match(failed.stderr, /matching CLI release/);
  await noSkill(failedInstall);
  const partialRerun = await run(failedInstall, ["--install-dir", failedInstall.bin, "--force"]);
  assert.equal(partialRerun.code, 1);
  assert.equal(partialRerun.calls.length, 0, "force must not authorize replacing partially published CLI roles");
}
