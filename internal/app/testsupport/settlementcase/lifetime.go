package settlementcase

import (
	"os"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeplacement "github.com/hishamkaram/delegation-layer/internal/task/lifetime/placement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

func RecordLifetime(t *testing.T, td *taskdir.TaskDir, placement *lifetimeplacement.LifetimeCustodyPlacement) {
	t.Helper()
	boot, err := bootid.Current()
	Require(t, err)
	self, err := processwatch.ObserveProcess(os.Getpid())
	Require(t, err)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	Require(t, err)
	defer func() {
		if closeErr := owner.Release(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	deadline := time.Now().UTC().Add(time.Hour)
	_, err = td.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "pg:" + td.TaskID, BootID: boot, Deadline: deadline})
	Require(t, err)
	_, err = td.RecordLifetimeRegistrationContext(t.Context(), lifetimefacts.LifetimeRegistrationFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopeID: "pg:" + td.TaskID, BootID: boot, Deadline: deadline, CustodyPlacement: placement})
	Require(t, err)
	_, err = td.RecordLifetimeWorkerContext(t.Context(), lifetimefacts.LifetimeWorkerFacts{PID: 1 << 30, ProcessStart: self.StartToken(), BootID: boot})
	Require(t, err)
	_, err = td.RecordLifetimeLaunchContext(t.Context(), lifetimefacts.LifetimeLaunchFacts{Sequence: 1, PID: 1<<30 + 1, ProcessStart: self.StartToken(), PGID: 1<<30 + 1})
	Require(t, err)
}
