package dispatchresult

import (
	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/existingtask"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"
	workspaceadmission "github.com/hishamkaram/delegation-layer/internal/workspaces/admission"
)

type TaskRecordPresence uint8

const (
	RecordUnknown TaskRecordPresence = iota
	RecordAbsent
	RecordCreated
)

type DispatchPhase uint8

const (
	DispatchValidate DispatchPhase = iota
	DispatchOpenState
	DispatchGenerateID
	DispatchWorkspace
	DispatchProviderLookup
	DispatchProviderSelection
	DispatchPredecessor
	DispatchOpenTask
	DispatchResources
)

// DispatchResult preserves primary observations and later closure faults in
// execution order. It is not a second task state or an authorization cache.
type DispatchResult struct {
	// StoreCleanup owns the Store retained behind a failed lease release or Close.
	StoreCleanup *taskdir.Store

	Root, RootID, TaskID, Provider string
	// InteractionMode is empty until the mode is settled.
	InteractionMode interactionmode.Mode
	Team            *taskteam.TeamContext
	Record          TaskRecordPresence
	Creation        *taskcreation.CreationResult
	Existing        *existingtask.ExistingTaskResult
	Phase           DispatchPhase
	Failure         error
	Workspace       *workspaceadmission.AdmissionFinish
	StoreCloseError error
	// Resources is the latest invocation-local resource assessment of a fresh
	// admission. It is nil when the task ID was not definitely absent.
	Resources *resourceadmission.Assessment
}
