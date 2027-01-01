import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { chmod, mkdir, symlink, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { bashLoginFile } from "./subject.mjs";

// Each file prints its own name, so a real login bash shows which one it reads.
function readByBash(home) {
  const result = spawnSync("bash", ["-lc", ":"], { encoding: "utf8", env: { HOME: home, PATH: process.env.PATH } });
  assert.ifError(result.error);
  return result.stdout.match(/^read=(.*)$/m)?.[1] ?? null;
}

export async function testStartupFile(root) {
  const layout = async (name, files) => {
    const home = join(root, name);
    await mkdir(home);
    for (const file of files) await writeFile(join(home, file), `echo read=${file}\n`);
    return home;
  };
  const check = async (home, expected, read = expected) => {
    assert.equal(await bashLoginFile(home), expected);
    assert.equal(readByBash(home), read);
  };
  await check(await layout("login-none", []), ".profile", null);
  await check(await layout("login-last", [".profile"]), ".profile");
  await check(await layout("login-middle", [".bash_login", ".profile"]), ".bash_login");
  await check(await layout("login-first", [".bash_profile", ".bash_login", ".profile"]), ".bash_profile");

  const broken = await layout("login-broken-link", [".profile"]);
  await symlink(join(broken, "nothing"), join(broken, ".bash_profile"));
  await check(broken, ".profile");

  // A link that exists but leads nowhere reachable stops bash, like an unreadable file.
  const loop = await layout("login-link-loop", [".profile"]);
  await symlink(".bash_profile", join(loop, ".bash_profile"));
  await check(loop, ".bash_profile", null);

  // Bash reports an unreadable file and reads no other. Root can read every file.
  if (process.getuid() === 0) return;
  const unreadable = await layout("login-unreadable", [".bash_profile", ".profile"]);
  await chmod(join(unreadable, ".bash_profile"), 0o200);
  await check(unreadable, ".bash_profile", null);
}
