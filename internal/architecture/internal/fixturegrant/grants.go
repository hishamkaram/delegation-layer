// Package fixturegrant owns the exact journal seeds, admission probes and report reads used by fixtures.
package fixturegrant

import (
	"github.com/hishamkaram/delegation-layer/internal/architecture/layer"
)

type Grant struct {
	Caller string
	Target string
}

const observe = "internal/taskdir.ObserveControlReads"

// Reports remain report-only even though their exact read is permitted.
func Reports() []Grant {
	return []Grant{
		{"internal/taskdir/testsupport/controlfixture.Read", observe},
		{"internal/app/testsupport/acceptancereceipt.Read", observe},
		{"internal/workspace/internal/testsupport.ControlRecordNames", observe},
		{"internal/app/testsupport/nativeintent.requireNativeIntentAbsenceWitness", "internal/guardian/closure.ReadClosureProof"},
	}
}

// Each entry permits a single fixture to establish its specific precondition.
// No counterpart in its package inherits that authority.
func All() []Grant {
	const put = "(*internal/taskdir.ControlDir).Put"
	const withContext = "(*internal/taskdir.ControlDir).PutContext"
	const permit = "(*internal/workspace/operation.Operation).SubmissionPermit"
	return append(Reports(),
		// Historical group journals and transfers.
		Grant{"internal/supervisor/internal/generationfixture.WriteGenerationGroup", put},
		Grant{"internal/app/infrastructurehost/testsupport/upgradejournal.CompletedInspection", put},
		Grant{"internal/app/testsupport/generationrecord.WriteGroup", put},
		Grant{"internal/remote/payload/internal/transferfixture.SentOrigin", withContext},
		Grant{"internal/app/testsupport/gatewayupgrade/internal/inspectionstate.Seed", withContext},
		// Start from a recorded resident, including a historical intent.
		Grant{"internal/app/infrastructurehost/testsupport/stoppeer.Publish", withContext},
		Grant{"internal/app/testsupport/residentfixture.publishResourceResidentIntent", withContext},
		Grant{"internal/gatewaycommand/testsupport/repairfixture.WriteHistoricalIntent", withContext},
		// Direct expiry probes must be refused. Staged recovery seeds a
		// consumed permit and its matching receipt before exercising replay.
		Grant{"internal/app/testsupport/operationdeadline.SchedulingExpiredReplayOnlyClosesOriginalHelper", permit},
		Grant{"internal/app/testsupport/operationdeadline.verifyExpiredWorkspaceReplay", permit},
		Grant{"internal/app/testsupport/stagedreplay.prepareWorkspaceStagedRecovery", permit},
	)
}

// Use tracks only resolved, exercised grants. A registered caller moved
// into ordinary code cannot bring test authority along with it.
type Use map[Grant]bool

func New() Use {
	used := Use{}
	for _, grant := range All() {
		used[grant] = false
	}
	return used
}

func (used Use) Allow(pkg, caller, target string) bool {
	grant := Grant{caller, target}
	if _, ok := used[grant]; !ok || !layer.Fixture(pkg) {
		return false
	}
	used[grant] = true
	return true
}
