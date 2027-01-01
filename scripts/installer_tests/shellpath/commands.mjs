import assert from "node:assert/strict";
import { pathCommands } from "./subject.mjs";

const directory = "/Users/you/.local/bin";
const facts = { platform: "linux", directory, bashLoginFile: ".profile" };

export function testCommands() {
  const line = `export PATH=${directory}:"$PATH"`;
  for (const [shell, platform, append] of [
    ["/bin/zsh", "darwin", '>> "${ZDOTDIR:-$HOME}/.zshrc"'],
    ["/usr/bin/zsh", "linux", '>> "${ZDOTDIR:-$HOME}/.zshrc"'],
    ["/bin/bash", "darwin", ">> ~/.profile"],
    ["/opt/homebrew/bin/bash", "linux", "| tee -a ~/.bashrc ~/.profile"],
  ]) {
    assert.deepEqual(pathCommands({ ...facts, shell, platform }), {
      kind: "commands", shell: shell.split("/").at(-1), now: line,
      lasting: `printf '\\n%s\\n' '${line}' ${append}`,
    }, `${shell} on ${platform}`);
  }
  for (const platform of ["darwin", "linux"]) {
    assert.deepEqual(pathCommands({ ...facts, shell: "/usr/bin/fish", platform }), {
      kind: "commands", shell: "fish", now: `set -gx PATH ${directory} $PATH`,
      lasting: `printf '\\n%s\\n' 'set -gx PATH ${directory} $PATH' >> $__fish_config_dir/config.fish`,
    });
  }
  for (const shell of ["/bin/tcsh", "/usr/bin/nu", "", undefined, "/bin/constructor"]) {
    assert.deepEqual(pathCommands({ ...facts, shell }), { kind: "manual" }, String(shell));
  }
  for (const unusable of ["/a:b", "/a\nb", "/a\u001bb"]) {
    assert.deepEqual(pathCommands({ ...facts, shell: "/bin/zsh", directory: unusable }), { kind: "unusable" });
  }
  // The quoted word is one argument, so nothing in the directory name can run or expand.
  assert.equal(pathCommands({ ...facts, shell: "/bin/zsh", directory: "/my dir/a'b\\c" }).now,
    `export PATH='/my dir/a'\\''b'\\\\'c':"$PATH"`);
}
