package dispatchscope

import (
	"context"

	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/resourcegate"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"
	teamcontract "github.com/hishamkaram/delegation-layer/internal/teams/contract"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

// TaskStoreOpener supplies the application's predicate composition. The calling
// workflow owns each returned store and closes it at the original boundary.
type TaskStoreOpener func(root string, create bool) (*taskdir.Store, error)

// ContinuationProfiles binds the recorded provider contract to the configured
// candidate factory in the supplied launch scope. Injected Current hooks
// retain their existing semantics.
type ContinuationProfiles func(taskmeta.MetaRecord, []string) admissionprofile.Profiles

// MemberLookup is the lifecycle's narrow read port; no catalog is opened for a
// request without a Team target or for recovery of an already persisted task.
type MemberLookup func(context.Context, taskteam.TeamTarget, string, string, string) (teamcontract.ResolvedMember, error)

type TeamProjectCheck func(context.Context, taskteam.TeamReference, string, string) error

// DispatchOptions carries one launch scope: Creation.Admission.Profiles owns
// it, and every workflow consumer derives its environment from that value.
type DispatchOptions struct {
	Creation             taskcreation.CreationOptions
	Catalog              commonprovider.Catalog
	Workspace            workspacesubmission.OperationOptions
	OpenStore            TaskStoreOpener
	ContinuationProfiles ContinuationProfiles
	// ResourceGuards selects the invocation-local fresh-admission checks.
	ResourceGuards resourceadmission.GuardPolicy
	// Resources checks fresh ordinary admissions only. Nil selects the native
	// resourceadmission checker when a fresh admission first needs it.
	Resources        resourcegate.ResourceChecker
	Members          MemberLookup
	CheckTeamProject TeamProjectCheck
	// initial is the invocation-local assessment a continuation
	// already took for the dispatch it owns, so the dispatch does not sample
	// again. Freshness is still enforced before the task record is written.
	initial resourcegate.Initial
}
