package testsupport

import (
	"context"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeplacement "github.com/hishamkaram/delegation-layer/internal/task/lifetime/placement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// LifetimeOpen leaves the recorded lifetime without a termination.
const LifetimeOpen = ""

// custodyLifetimeRecords is the task or inspection journal a test records a
// lifetime in, under the family's own owner lease.
type custodyLifetimeRecords interface {
	guardiansetup.Records
	AcquireLifetimeOwner(context.Context) (*taskdir.LifetimeOwnerLease, error)
	ReadLifetimeWorkerContext(context.Context) (*lifetimerecord.LifetimeWorkerRecord, error)
}

// RecordLifetime records a registered lifetime with placement, closed by
// a native termination with cause unless cause is LifetimeOpen.
func RecordLifetime(t *testing.T, td custodyLifetimeRecords, placement *lifetimeplacement.LifetimeCustodyPlacement, cause string) *lifetimerecord.LifetimeRegistrationRecord {
	t.Helper()
	return RecordLifetimeUntil(t, td, placement, cause, time.Now().UTC().Add(time.Hour))
}

// RecordLifetimeUntil records with the journal's own deadline, which an
// inspection journal requires.
func RecordLifetimeUntil(t *testing.T, td custodyLifetimeRecords, placement *lifetimeplacement.LifetimeCustodyPlacement, cause string, deadline time.Time) *lifetimerecord.LifetimeRegistrationRecord {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	owner, err := ownerlease.Acquire(ctx, t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	if _, err = td.RecordLifetimeIntentContext(ctx, lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeCgroupV2, Assurance: lifetimerecord.LifetimeAssuranceExact, ScopePlan: "custody-plan", BootID: "custody-boot", Deadline: deadline}); err != nil {
		t.Fatal(err)
	}
	registration, err := td.RecordLifetimeRegistrationContext(ctx, lifetimefacts.LifetimeRegistrationFacts{ScopeKind: lifetimerecord.LifetimeScopeCgroupV2, Assurance: lifetimerecord.LifetimeAssuranceExact, ScopeID: "custody-scope", BootID: "custody-boot", Deadline: deadline, CustodyPlacement: placement})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = td.RecordLifetimeWorkerContext(ctx, lifetimefacts.LifetimeWorkerFacts{PID: 4242, ProcessStart: "custody-worker-start", BootID: "custody-boot"}); err != nil {
		t.Fatal(err)
	}
	if cause == LifetimeOpen {
		return registration
	}
	if _, err = td.RecordLifetimeTerminationContext(ctx, cause); err != nil {
		t.Fatal(err)
	}
	worker, err := td.ReadLifetimeWorkerContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := controlrecord.MarshalCanonical(worker)
	if err != nil {
		t.Fatal(err)
	}
	workerDigest := taskdigest.ComputeSHA256(encoded)
	exitCode := 1
	if _, err = td.RecordLifetimeWorkerWaitContext(ctx, lifetimefacts.LifetimeWorkerWaitFacts{WorkerSHA256: workerDigest, ChildPID: 4242, Result: lifetimerecord.LifetimeWorkerWaitExitError, ExitCode: &exitCode}); err != nil {
		t.Fatal(err)
	}
	return registration
}
