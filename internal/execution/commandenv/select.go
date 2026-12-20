package commandenv

import (
	"github.com/hishamkaram/delegation-layer/internal/execution/plan"
)

// Inherited returns the explicit environment for a command
// in directory that inherits captured: a copy of captured followed by the
// host's implicit working directory entries, as exec.Cmd adds them when it
// inherits the process environment. It never reads the process environment,
// never aliases captured, and never returns nil.
func Inherited(captured []string, directory string) []string {
	entries := implicitWorkingDirectoryEntries(directory)
	environment := make([]string, 0, len(captured)+len(entries))
	return append(append(environment, captured...), entries...)
}

// Select returns the single environment of the child. An explicit plan environment wins, including
// a non-nil empty one, and is never extended. A nil plan environment selects
// the snapshot captured at Run entry plus the host's implicit working
// directory entries, so the launch matches the historical implicit inheritance
// of exec.Cmd. The result is never nil.
func Select(plan plan.Plan, captured []string) []string {
	if plan.Environment != nil {
		return append([]string{}, plan.Environment...)
	}
	return Inherited(captured, plan.Directory)
}
