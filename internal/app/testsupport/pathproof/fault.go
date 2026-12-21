package pathproof

import (
	"errors"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// Fault fails and counts directory barriers whose path contains
// Scope. With Callers set, only barriers reached through every named function
// fail; every other one succeeds.
type Fault struct {
	faultfixture.BaseFaultInjector
	Scope    string
	Callers  []string
	Barriers atomic.Int32
}

func (f *Fault) OnDirBarrier(path string) error {
	if !strings.Contains(path, f.Scope) || !reachedThrough(f.Callers) {
		return nil
	}
	f.Barriers.Add(1)
	return errors.New("injected proof failure")
}

// reachedThrough reports whether every named function is on the caller's
// stack. A name matches a frame by its package-qualified suffix.
func reachedThrough(functions []string) bool {
	pcs := make([]uintptr, 128)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	remaining := slices.Clone(functions)
	for {
		frame, more := frames.Next()
		remaining = slices.DeleteFunc(remaining, func(name string) bool { return strings.HasSuffix(frame.Function, name) })
		if !more {
			return len(remaining) == 0
		}
	}
}

func Result(id string) *Fault {
	return &Fault{
		Scope:   filepath.Join("workspace-operations", id),
		Callers: []string{"/internal/workspaces/result.acceptedClosedWorkspaceOperation", "/internal/workspace/operation.(*Operation).Result"},
	}
}
