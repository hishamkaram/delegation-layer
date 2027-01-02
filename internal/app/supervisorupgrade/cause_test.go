package supervisorupgrade_test

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorupgrade"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskids"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/entryrefusal"
)

// An entry that the owner refused explains the reply only when nothing else
// failed. A fault of the client beside it stays visible.
func TestRefusedEntryDoesNotHideAClientFault(t *testing.T) {
	entry := entryrefusal.Entry{RootID: taskids.First, Folder: "workspaces", Kind: "workspace resource", Name: "odd"}
	fact := infraupgrade.FailureFact(entry.Unexpected(nil))
	if refused := entryrefusal.Of(supervisorupgrade.FactCause(fact, nil)); refused == nil || refused.Name != "workspaces/odd" {
		t.Fatalf("refusal = %+v", refused)
	}
	clientFault := errors.New("client cleanup failed")
	cause := supervisorupgrade.FactCause(fact, clientFault)
	if !errors.Is(cause, clientFault) || entryrefusal.Of(cause) != nil {
		t.Fatalf("client fault lost beside the entry: %v", cause)
	}
}
