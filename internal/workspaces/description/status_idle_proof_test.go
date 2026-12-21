package description

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wscapture "github.com/hishamkaram/delegation-layer/internal/workspaces/capture"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

// journalProofCounter counts the proofs issued for one journal directory.
type journalProofCounter struct {
	faultfixture.BaseFaultInjector
	dir    string
	proofs int
}

func (c *journalProofCounter) OnDirBarrier(path string) error {
	if path == c.dir {
		c.proofs++
	}
	return nil
}

// Workspace status reconciles, so its load proves the request it acts on.
// On an idle workspace that is the only proof: an absent reservation or use
// record proves nothing, and the description that follows is a report.
func TestIdleWorkspaceStatusProvesOnlyItsLoad(t *testing.T) {
	store, established := newDescribedTaskStore(t)
	id := established.Request().WorkspaceID
	counter := &journalProofCounter{dir: filepath.Join(store.Root, "workspaces", id)}
	store.SetFaultInjector(counter)
	t.Cleanup(func() { store.SetFaultInjector(nil) })

	resource, err := workspaceresource.LoadResource(t.Context(), store, id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := resource.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if counter.proofs != 1 {
		t.Fatalf("acting load issued %d proofs, want the one for its request", counter.proofs)
	}
	if err = wscapture.ReconcileUse(t.Context(), store, resource, wssubmission.OperationOptions{}); err != nil {
		t.Fatal(err)
	}
	if counter.proofs != 1 {
		t.Fatalf("reconciling an idle workspace issued %d more proofs; absent records prove nothing", counter.proofs-1)
	}
	// A sealed earlier use gives the description records to read.
	sealTaskUse(t, established, seedTaskUse(t, established, strings.Repeat("1", 32)), strings.Repeat("3", 32))
	before := counter.proofs
	description, err := Describe(t.Context(), resource)
	if err != nil || description.Capture == nil {
		t.Fatalf("description of a sealed use = %+v, %v", description, err)
	}
	if counter.proofs != before {
		t.Fatalf("describing the workspace issued %d proofs; a report issues none", counter.proofs-before)
	}
}
