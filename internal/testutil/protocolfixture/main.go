package main

import (
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/candidate"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/claim"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/cleanup"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/collection"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/inspection"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/lockhold"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/prepare"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/reconcile"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/scavenge"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/seal"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/session"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/waitfile"
)

const usageText = `protocolfixture - test helper exercising internal/taskdir durable protocol

Usage: protocolfixture <subcommand> [flags]

Available subcommands:
  prepare    - Prepare task directory, brief.md, task.json, and meta.json
  claim      - Prepare submission or start authority with one-use permits
  seal       - Own a finite runner through raw capture and provider.exit sealing
  collect    - Validate sealed evidence and publish payload and outcome
  candidate  - Stage and commit candidate files at store seam
  inspect    - Observational inspection of task directory state
  scavenge   - Run store scavenger to clean abandoned stage files
  lock-hold  - Hold locks, test close-on-exec, or test kernel release on self-exit
  session    - Claim or release durable continuation sessions
  reconcile  - Read finite fake supervisor observations without new authority
  wait       - Deterministic synchronization helper polling for a wait-file
`

func printUsage() int {
	if _, err := fmt.Fprint(os.Stdout, usageText); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func executeFixture(args []string) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		return printUsage()
	}
	commands := map[string]func([]string, *cleanup.Result) int{
		"prepare": prepare.Run, "claim": claim.Run, "seal": seal.Run, "collect": collection.Run,
		"candidate": candidate.Run, "inspect": inspection.Run, "scavenge": scavenge.Run,
		"lock-hold": lockhold.Run, "session": session.Run, "reconcile": reconcile.Run,
	}
	if args[0] == "wait" {
		return waitfile.Run(args[1:])
	}
	command, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(os.Stderr, "unknown subcommand: %s\n", args[0])
		return 2
	}
	var result cleanup.Result
	code := command(args[1:], &result)
	return result.Exit(code)
}

func main() {
	code := executeFixture(os.Args[1:])
	os.Exit(code)
}
