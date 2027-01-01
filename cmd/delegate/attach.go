package main

import (
	"fmt"
	"io"
	"os"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	tuiattach "github.com/hishamkaram/delegation-layer/internal/tui/attach"
)

// showTask shows one task as a conversation. The selected release takes over
// if there is one, but nothing is registered or updated for it.
func showTask(a app.Arguments, args []string, stdout, stderr io.Writer) int {
	own := thisRelease()
	target, err := own.viewing(a.Root)
	if err == nil && target != "" {
		err = diagnostic.Launch.Wrap(syscall.Exec(target, append([]string{target}, args...), os.Environ()))
	}
	if err != nil {
		if _, writeErr := fmt.Fprintln(stderr, "Showing the task with this copy of Delegate.", diagnostic.Summary(err, diagnostic.Selection)); writeErr != nil {
			return 1
		}
	}
	return tuiattach.Launch(a, app.Dependencies{PublisherVersion: version, Input: os.Stdin}, own.mayStart, os.Stdin, stdout, stderr)
}
