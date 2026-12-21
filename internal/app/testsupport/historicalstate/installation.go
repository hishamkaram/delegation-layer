package historicalstate

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalgroup"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func (transition Transition) RequireInstalledGroup(t *testing.T, store *taskdir.Store, head grouprecord.GroupRequestRecord) {
	t.Helper()
	active := transition.Successor
	if complete, completeErr := generationhistory.Complete(transition.Root, active); completeErr != nil || !complete {
		t.Fatalf("installed B migration incomplete: complete=%t err=%v", complete, completeErr)
	}
	transition.RequireDaemon(t)
	transition.RequireHistory(t)
	transition.RequireRetiredJournal(t)
	// Installation-only replacement retains the exact inspection request:
	// its owner's logical group identity ignores executable coordinates.
	historicalgroup.RequireUnchanged(t, store, head)
	present, matches, err := inspectiongroup.GroupHeadMatchesBinding(t.Context(), store, active)
	if err != nil || !present || !matches {
		t.Fatalf("original inspection provenance does not match B: present=%t matches=%t err=%v", present, matches, err)
	}
}
