//go:build linux || darwin

package lifetime_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/installerfixture"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/terminal"
	"github.com/hishamkaram/delegation-layer/internal/testutil/raceenv"
)

// This owner-local fixture needs private identity-verified signal primitives.
// Keeping it here avoids a production signal API or a second lifetime owner.
// Python owns its PTY and private paths; this guardian owns the installed TUI's
// Start, sole Wait, signal requests and independently proven scope closure.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "--test-installer-interrupt" {
		if len(os.Args) != 3 {
			fmt.Fprintln(os.Stderr, "installer interruption requires one fixed case")
			os.Exit(1)
		}
		code, err := installerfixture.Run(os.Args[2], lifetime.SignalHostFixture)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, "installer child joined")
		os.Exit(code)
	}
	if len(os.Args) == 2 && os.Args[1] == "--test-tui-terminal-raw-exit" {
		if err := terminal.LeaveRaw(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == "--test-tui-terminal" {
		if err := terminal.Run(os.Args[2:], lifetime.SignalHostFixture); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if code, handled := lifetime.RunProcessGroupPinMode(os.Args[1:]); handled {
		os.Exit(code)
	}
	raceenv.ShortenChildExits()
	os.Exit(m.Run())
}
