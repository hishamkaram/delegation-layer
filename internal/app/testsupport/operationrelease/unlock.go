package operationrelease

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/lockfault"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
)

var ErrUnlock = errors.New("operation lifetime owner unlock failed")

// Inject fails releasing operationID's lifetime
// owner once. Recovery of a helper with no lifetime intent then returns the
// production joined error: pending plus this concrete release fault.
func Inject(t *testing.T, store *taskdir.Store, operationID string) *lockfault.Unlock {
	t.Helper()
	fault := &lockfault.Unlock{Path: filepath.Join(store.Root, "workspace-operations", operationID, ".lifetime-owner.lock"), Failure: ErrUnlock}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	return fault
}

// RequireResponse asserts the selected operation keeps its ID and
// is projected as pending guidance only when no concrete fault is joined.
func RequireResponse(t *testing.T, result commandcapture.Result, operationID string, fault *lockfault.Unlock) {
	t.Helper()
	if result.Response.Workspace == nil || result.Response.Workspace.OperationID != operationID {
		t.Fatalf("operation response lost its ID: %+v", result)
	}
	if fault == nil {
		if result.Code != 3 || result.Response.Workspace.NextAction != "watch_workspace" {
			t.Fatalf("pending operation response = %+v", result)
		}
		return
	}
	if !fault.Fired || result.Code != 1 || !errors.Is(result.Err, ErrUnlock) || !errors.Is(result.Err, workspace.ErrPending) {
		t.Fatalf("joined owner fault response = %+v; want exit 1 with the whole fault", result)
	}
}
