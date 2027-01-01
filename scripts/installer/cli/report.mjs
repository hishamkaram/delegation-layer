import { shellQuote } from "../shell.mjs";

const pathNotes = Object.freeze({
  ready: "on PATH",
  missing: "not on PATH",
  shadowed: "another delegate is first on PATH",
  unknown: "PATH could not be checked",
});

export function printSelectedCli(cli, report) {
  report(`Selected CLI: ${cli.executable} (${pathNotes[cli.pathState]})`);
}

export function printPathDetail(cli, report) {
  if (cli.pathState === "ready") return;
  const pathSelection = cli.pathSelection.kind === "unknown" ? "unknown (PATH inspection unavailable)" : cli.pathSelection.executable ?? "none";
  report(`Manual PATH step: put ${cli.directory} before other Delegate installations on PATH. Current PATH selection: ${pathSelection}. Until PATH is verified, use this absolute command for passive checks: ${shellQuote(cli.executable)} doctor --json`);
}
