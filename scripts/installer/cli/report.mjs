import { shellQuote } from "../shell.mjs";

export function printSelectedCli(cli, report) {
  report(`Selected CLI: ${cli.executable}`);
  if (cli.pathAction) {
    const pathSelection = cli.pathSelection.kind === "unknown" ? "unknown (PATH inspection unavailable)" : cli.pathSelection.executable ?? "none";
    report(`Manual PATH step: put ${cli.directory} before other Delegate installations on PATH. Current PATH selection: ${pathSelection}. Until PATH is verified, use this absolute command for passive checks: ${shellQuote(cli.executable)} doctor --json`);
  }
}
