import { basename } from "node:path";
import { shellWord } from "../shell.mjs";

const exportLine = (directory) => `export PATH=${shellWord(directory)}:"$PATH"`;

// Each file is one that a new terminal reads after the system has built PATH.
// The person's own shell expands the variables here, because setup cannot see
// the ones that are not exported.
const shells = new Map([
  ["zsh", { line: exportLine, append: () => '>> "${ZDOTDIR:-$HOME}/.zshrc"' }],
  ["bash", {
    line: exportLine,
    // Login shells do not read .bashrc, and others read nothing else. macOS
    // terminals start login shells. Linux has both: a desktop terminal is not a
    // login shell, but SSH is, and so is the `bash -l` that some agents run.
    append: ({ platform, bashLoginFile }) => platform === "darwin"
      ? `>> ~/${bashLoginFile}` : `| tee -a ~/.bashrc ~/${bashLoginFile}`,
  }],
  ["fish", {
    // fish_add_path loses its entry in new shells that set a global fish_user_paths.
    line: (directory) => `set -gx PATH ${shellWord(directory)} $PATH`,
    append: () => ">> $__fish_config_dir/config.fish",
  }],
]);

export function pathCommands({ shell, platform, directory, bashLoginFile }) {
  if (/[:\p{Cc}]/u.test(directory)) return { kind: "unusable" };
  const name = basename(shell ?? "");
  const rules = shells.get(name);
  if (!rules) return { kind: "manual" };
  const now = rules.line(directory);
  // The first newline protects a startup file that does not end with one. A
  // second run repeats a harmless line.
  const lasting = `printf '\\n%s\\n' ${shellWord(now)} ${rules.append({ platform, bashLoginFile })}`;
  return { kind: "commands", shell: name, now, lasting };
}
