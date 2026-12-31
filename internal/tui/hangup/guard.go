package hangup

import (
	"os"
	"os/signal"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/app"
)

// HoldHangupUntilExit is called only by process entrypoints before a screen runs.
// Its additive subscription survives Run's temporary watcher so a late kernel
// HUP cannot restore the default action during final cleanup. The process owns
// this channel until os.Exit; reusable Run/Launch never install this guard.
func HoldHangupUntilExit(args []string) {
	parsed, err := app.ParseArguments(args)
	if err != nil || !parsed.OwnsTerminal() {
		return
	}
	hangups := make(chan os.Signal, 1)
	signal.Notify(hangups, syscall.SIGHUP)
}
