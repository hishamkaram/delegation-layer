package nativecatalog

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestPiContinuationRequiresMatchingWorkspace(t *testing.T) {
	request := taskspec.TaskRecord{Provider: config.ProviderPiJSON, Mode: config.ModeReadOnly, CanonicalCwd: "/workspace/current"}
	predecessor := request
	if err := New().ValidateContinuation(predecessor, metarecord.MetaRecord{}, request); err != nil {
		t.Fatalf("same workspace rejected: %v", err)
	}
	predecessor.CanonicalCwd = "/workspace/other"
	if err := New().ValidateContinuation(predecessor, metarecord.MetaRecord{}, request); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("cross-workspace Pi continuation error=%v", err)
	}
}
