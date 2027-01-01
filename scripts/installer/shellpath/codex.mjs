// Codex runs commands in zsh or bash, whichever shell the person uses. Its
// background server keeps the PATH that it started with, so only a line in a
// startup file of these shells reaches it without a restart.
export function reachesRunningCodex(shell) {
  return shell === "zsh" || shell === "bash";
}
