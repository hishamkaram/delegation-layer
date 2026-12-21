package generation

import (
	"context"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Generation is a value derived from the canonical journals. Pueue's completed lifecycle journal selects Active; the
// inspection journal can only identify an exact edge that still needs its
// publication completed.
type Generation struct {
	Active           supervisorref.SupervisorRef
	Found            bool
	PrivateAuthority bool
	GroupHead        grouprecord.GroupRequestRecord
	GroupPresent     bool
	GroupMigrated    bool
	GroupCleanupDue  bool
}

type privateSuccessorResolver func(context.Context, string, supervisorref.SupervisorRef) (supervisorref.SupervisorRef, bool, error)

type privateSupervisorAuthority struct {
	Active      supervisorref.SupervisorRef
	Found       bool
	Initialized bool
}
