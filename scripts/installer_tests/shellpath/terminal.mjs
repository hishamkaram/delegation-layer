// Runs the exact commands that setup prints, in the real shells, with a temporary
// home. Each new shell starts in every way that a new terminal starts it on this system.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { closeSync, openSync, writeFileSync } from "node:fs";
import { chmod, mkdir, readFile, writeFile } from "node:fs/promises";
import { basename, join } from "node:path";
import { bashLoginFile, pathCommands } from "./subject.mjs";

const systemPath = "/usr/bin:/bin:/usr/sbin:/sbin";
// macOS terminals start login shells. Linux desktop terminals do not, but SSH does.
const startings = process.platform === "darwin" ? [["-l"]] : [[], ["-l"]];

function locate(name) {
  const found = spawnSync("sh", ["-c", `command -v ${name}`], { encoding: "utf8" });
  return found.status === 0 ? found.stdout.trim() : null;
}

function start(shell, home, script, starting = startings[0]) {
  // fish refuses a socket as input, which is what Node gives a child by default.
  const typed = join(home, "typed");
  writeFileSync(typed, `${script}\nexit\n`);
  const input = openSync(typed, "r");
  try {
    const result = spawnSync(shell, [...starting, "-i"], {
      stdio: [input, "pipe", "pipe"], encoding: "utf8", timeout: 30_000,
      env: { HOME: home, PATH: systemPath, TERM: "dumb", SHELL: shell, USER: "tester" },
    });
    assert.ifError(result.error);
    return result;
  } finally {
    closeSync(input);
  }
}

// The marker separates the answer from prompts and startup messages.
function look(shell, home, { before = "", starting } = {}) {
  const { stdout, stderr } = start(shell, home, `${before}\nprintf 'found=%s=%s=\\n' "$(command -v delegate)" "$KEEP"`.trimStart(), starting);
  const answers = [...stdout.matchAll(/^.*found=((?:\/.*?)?)=(\w*)=$/gm)];
  assert.ok(answers.length, `${shell} gave no answer\n${stdout}\n${stderr}`);
  return { path: answers.at(-1)[1], keep: answers.at(-1)[2] };
}

function found(shell, home, options) {
  const answer = look(shell, home, options);
  assert.ok(answer.path, `${shell} did not find delegate`);
  return answer;
}

async function delegateIn(directory) {
  await mkdir(directory, { recursive: true });
  await writeFile(join(directory, "delegate"), "#!/bin/sh\nexit 0\n");
  await chmod(join(directory, "delegate"), 0o755);
}

async function check({ shell, home, directory, startups = [], keep, prepare }) {
  await mkdir(home, { recursive: true });
  if (prepare) await prepare(home);
  for (const startup of startups) {
    await mkdir(join(home, startup, ".."), { recursive: true });
    // No final newline: an append that assumes one would corrupt this line.
    await writeFile(join(home, startup), keep);
  }
  const commands = pathCommands({ shell, platform: process.platform, directory, bashLoginFile: await bashLoginFile(home) });
  assert.equal(commands.kind, "commands");
  const expected = join(directory, "delegate");
  assert.equal(found(shell, home, { before: commands.now }).path, expected, `${shell} now`);
  start(shell, home, `${commands.lasting}\n${commands.lasting}`);
  for (const starting of startings) {
    const fresh = found(shell, home, { starting });
    assert.equal(fresh.path, expected, `${shell} ${starting} new terminal`);
    if (startups.length) assert.equal(fresh.keep, "1", `${shell} ${starting} must keep the existing startup files working`);
  }
}

// The command can append to a file that the shell cannot read. Setup tells the
// person to look at that file when the check fails, so this must be the repair.
async function checkUnreadable({ shell, home, directory, startup }) {
  await mkdir(home);
  const file = join(home, startup);
  await writeFile(file, "");
  await chmod(file, 0o200);
  const commands = pathCommands({ shell, platform: process.platform, directory, bashLoginFile: await bashLoginFile(home) });
  const expected = join(directory, "delegate");
  start(shell, home, commands.lasting);
  // A login shell can still find an installation of the computer that runs this test.
  assert.notEqual(look(shell, home, { starting: ["-l"] }).path, expected, `${shell} must not read ${startup}`);
  await chmod(file, 0o600);
  assert.equal(found(shell, home, { starting: ["-l"] }).path, expected);
}

export async function testTerminals(root) {
  const plain = join(root, "plain/bin");
  const hostile = join(root, `my dir/a'b"c!d$HOME\\e`);
  const other = join(root, "other/bin");
  for (const directory of [plain, hostile, other]) await delegateIn(directory);
  const skipped = [];
  const required = process.env.DELEGATE_REQUIRE_SHELLS === "1";
  const available = (name) => {
    const shell = locate(name);
    if (shell) return shell;
    assert.ok(!required, `${name} is required here but is not installed`);
    skipped.push(name);
    return null;
  };

  let count = 0;
  const nextHome = () => join(root, `home-${count += 1}`);
  const run = async (facts) => check({ ...facts, home: nextHome() });
  const runUnreadable = async (facts) => {
    // Root can read every file.
    if (process.getuid() !== 0) await checkUnreadable({ ...facts, directory: plain, home: nextHome() });
  };

  const zsh = available("zsh");
  if (zsh) {
    await run({ shell: zsh, directory: plain });
    await run({ shell: zsh, directory: hostile, startups: [".zshrc"], keep: "KEEP=1" });
    // The common setup: ~/.zshenv moves the other files and does not export the variable.
    await run({
      shell: zsh, directory: plain, startups: ["moved/.zshrc"], keep: "KEEP=1",
      prepare: (home) => writeFile(join(home, ".zshenv"), "ZDOTDIR=$HOME/moved"),
    });
    await runUnreadable({ shell: zsh, startup: ".zshrc" });
  }

  const bashes = new Set([available("bash"), "/bin/bash"].filter(Boolean));
  // None of these login files reads .bashrc, so neither kind of bash sees the other's file.
  const loginFiles = [".bash_profile", ".bash_login", ".profile"];
  for (const shell of bashes) {
    await run({ shell, directory: plain });
    for (const loginFile of loginFiles) {
      const startups = process.platform === "darwin" ? [loginFile] : [".bashrc", loginFile];
      await run({ shell, directory: hostile, startups, keep: "KEEP=1" });
    }
  }
  // A new .bash_profile would switch off the person's .profile.
  await assert.rejects(readFile(join(root, `home-${count}`, ".bash_profile")), { code: "ENOENT" });
  for (const shell of bashes) await runUnreadable({ shell, startup: ".bash_profile" });

  const fish = available("fish");
  if (fish) {
    const startups = [".config/fish/config.fish"];
    await run({ shell: fish, directory: plain });
    await run({ shell: fish, directory: hostile, startups, keep: "set -g KEEP 1" });
    // fish_add_path loses to this line in every new shell.
    await run({ shell: fish, directory: plain, startups, keep: `set -g fish_user_paths ${other}; set -g KEEP 1` });
  }
  return { checked: [zsh, ...bashes, fish].filter(Boolean).map((path) => basename(path)), skipped };
}
