package guardian

import (
	"context"
	"net"
	"os/exec"
	"sync"
	"testing"
	"time"

	guardianbackoff "github.com/hishamkaram/delegation-layer/internal/guardian/internal/backoff"
	"github.com/hishamkaram/delegation-layer/internal/guardian/internal/ownerfixture"
	guardianrecordfixture "github.com/hishamkaram/delegation-layer/internal/guardian/internal/recordfixture"
	"github.com/hishamkaram/delegation-layer/internal/guardian/internal/scopefixture"
	guardiantimeline "github.com/hishamkaram/delegation-layer/internal/guardian/internal/testsupport/timeline"
	guardianwire "github.com/hishamkaram/delegation-layer/internal/guardian/internal/wire"
	"github.com/hishamkaram/delegation-layer/internal/guardian/internal/workerfixture"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
)

const (
	// lifetimeGuardianScenarioBudget caps one fixture scenario. It is a fixture
	// choice, not a runtime requirement: it is far above any scenario's real
	// cost so that host load cannot expire a call that has no timeout contract.
	lifetimeGuardianScenarioBudget = 10 * time.Minute
	// lifetimeGuardianScenarioReserve is kept free before the test binary's own
	// deadline so fixture cleanup and the Run join finish inside it.
	lifetimeGuardianScenarioReserve = 30 * time.Second
	// lifetimeGuardianCleanupWatchdogMargin extends the guardian's own cleanup
	// budget before the fixture reports a stuck Run. The report never releases
	// anything: cleanup keeps waiting for Run to exit.
	lifetimeGuardianCleanupWatchdogMargin = 5 * time.Second
)

// lifetimeGuardianScenarioDeadline returns the one finite, non-renewing
// deadline of a real-clock fixture scenario: now plus budget, bounded by the
// test binary's deadline less the cleanup reserve. A caller whose scenario runs
// on a fake clock (a synctest bubble, where t.Deadline panics) computes its own
// deadline on that clock instead; the two clock domains are never mixed.
func lifetimeGuardianScenarioDeadline(t *testing.T, budget time.Duration) time.Time {
	t.Helper()
	deadline := time.Now().Add(budget)
	if testDeadline, bounded := t.Deadline(); bounded {
		limit := testDeadline.Add(-lifetimeGuardianScenarioReserve)
		if limit.Before(deadline) {
			return limit
		}
	}
	return deadline
}

type lifetimeGuardianTestFixture struct {
	guardian       *Guardian
	client         *guardianwire.Codec
	clientConn     net.Conn
	serverConn     net.Conn
	worker         *workerfixture.Worker
	scope          *scopefixture.Scope
	records        *guardianrecordfixture.Journal
	owner          *ownerfixture.Lease
	timeline       *guardiantimeline.Timeline
	nowMu          sync.Mutex
	now            time.Time
	runDone        chan error
	runExited      chan struct{}
	cleanupRelease chan struct{}
	// scenarioDeadline is chosen by the fixture's caller in its own clock
	// domain and bounds every client call and Run join of the scenario.
	scenarioDeadline time.Time
}

func newLifetimeGuardianTestFixture(t *testing.T) *lifetimeGuardianTestFixture {
	return newLifetimeGuardianTestFixtureWithStartError(t, nil)
}

func newLifetimeGuardianTestFixtureWithStartError(t *testing.T, startErr error) *lifetimeGuardianTestFixture {
	return newLifetimeGuardianTestFixtureWithAssurance(t, startErr, lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative)
}

func newLifetimeGuardianTestFixtureWithAssurance(t *testing.T, startErr error, kind lifetimebackend.Kind, assurance lifetimebackend.Assurance) *lifetimeGuardianTestFixture {
	return newLifetimeGuardianTestFixtureWithAssuranceAndProof(t, startErr, kind, assurance, nil)
}

func newLifetimeGuardianTestFixtureWithAssuranceAndProof(t *testing.T, startErr error, kind lifetimebackend.Kind, assurance lifetimebackend.Assurance, callback func(context.Context, bool) error) *lifetimeGuardianTestFixture {
	return newLifetimeGuardianTestFixtureWithScopeSetup(t, startErr, kind, assurance, callback, nil)
}

func newLifetimeGuardianTestFixtureWithScopeSetup(
	t *testing.T,
	startErr error,
	kind lifetimebackend.Kind,
	assurance lifetimebackend.Assurance,
	callback func(context.Context, bool) error,
	setup func(*scopefixture.Scope),
) *lifetimeGuardianTestFixture {
	return newLifetimeGuardianTestFixtureWithOptions(t, startErr, kind, assurance, callback, setup, nil)
}

func newLifetimeGuardianTestFixtureWithOptions(
	t *testing.T,
	startErr error,
	kind lifetimebackend.Kind,
	assurance lifetimebackend.Assurance,
	callback func(context.Context, bool) error,
	setup func(*scopefixture.Scope),
	configure func(*guardiansetup.Options),
) *lifetimeGuardianTestFixture {
	return newLifetimeGuardianTestFixtureWithOptionsAndContext(
		t, t.Context(), lifetimeGuardianScenarioDeadline(t, lifetimeGuardianScenarioBudget),
		startErr, kind, assurance, callback, setup, configure,
	)
}

func newLifetimeGuardianTestFixtureWithOptionsAndContext(
	t *testing.T,
	runContext context.Context,
	scenarioDeadline time.Time,
	startErr error,
	kind lifetimebackend.Kind,
	assurance lifetimebackend.Assurance,
	callback func(context.Context, bool) error,
	setup func(*scopefixture.Scope),
	configure func(*guardiansetup.Options),
) *lifetimeGuardianTestFixture {
	t.Helper()
	if runContext == nil {
		t.Fatal("lifetime guardian test run context is required")
	}
	fixture, deadline := newLifetimeGuardianTestFixtureState(t, scenarioDeadline, startErr, kind, assurance, callback, setup)
	options := lifetimeGuardianTestOptions(fixture, deadline)
	if configure != nil {
		configure(&options)
	}
	startLifetimeGuardianTestRun(t, fixture, runContext, options)
	return fixture
}

func newLifetimeGuardianTestFixtureState(
	t *testing.T,
	scenarioDeadline time.Time,
	startErr error,
	kind lifetimebackend.Kind,
	assurance lifetimebackend.Assurance,
	callback func(context.Context, bool) error,
	setup func(*scopefixture.Scope),
) (*lifetimeGuardianTestFixture, time.Time) {
	t.Helper()
	if scenarioDeadline.IsZero() {
		t.Fatal("lifetime guardian test scenario deadline is required")
	}
	serverConn, clientConn := net.Pipe()
	timeline := &guardiantimeline.Timeline{}
	owner := ownerfixture.New(timeline)
	records := guardianrecordfixture.New(guardianrecordfixture.Script{Timeline: timeline})
	ref, err := lifetime.NewRef(kind, assurance, "test-scope")
	if err != nil {
		t.Fatal(err)
	}
	scope := scopefixture.New(ref, timeline)
	if setup != nil {
		setup(scope)
	}
	worker := workerfixture.New(timeline, startErr)
	cleanupRelease := make(chan struct{})
	records.Configure(func(script *guardianrecordfixture.Script) {
		script.CleanupRelease = cleanupRelease
	})
	deadline := time.Now().Add(time.Hour)
	fixture := &lifetimeGuardianTestFixture{
		clientConn:     clientConn,
		serverConn:     serverConn,
		worker:         worker,
		scope:          scope,
		records:        records,
		owner:          owner,
		timeline:       timeline,
		now:            deadline.Add(-time.Minute),
		cleanupRelease: cleanupRelease,

		scenarioDeadline: scenarioDeadline,
	}
	ownerKind := lifetimerecord.LifetimeOwnerTask
	if callback != nil {
		ownerKind = lifetimerecord.LifetimeOwnerInspection
	}
	records.Configure(func(script *guardianrecordfixture.Script) {
		script.OwnerKind = ownerKind
	})
	return fixture, deadline
}

func lifetimeGuardianTestOptions(
	fixture *lifetimeGuardianTestFixture,
	deadline time.Time,
) guardiansetup.Options {
	return guardiansetup.Options{
		RootID:    guardianrecordfixture.RootID,
		TaskID:    guardianrecordfixture.TaskID,
		OwnerKind: fixture.records.OwnerKind(),
		Deadline:  deadline,
		Records:   fixture.records,
		AcquireOwner: func(ctx context.Context) (guardiansetup.Owner, error) {
			if contextErr := ctx.Err(); contextErr != nil {
				return nil, contextErr
			}
			fixture.timeline.Add("acquire")
			return fixture.owner, nil
		},
		ReconcileOwned: func(context.Context) error {
			fixture.timeline.Add("scope-recovery")
			return nil
		},
		Worker:     exec.Command("unused-lifetime-worker"),
		Connection: fixture.serverConn,
		PlanFactory: func(string, string, string) (lifetimeplan.Plan, error) {
			return lifetimeplan.NewPlan(lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative, "pg:00000000000000000000000000000000")
		},
		ScopeFactory: func(lifetimeplan.Plan) (guardiansetup.Scope, error) {
			fixture.timeline.Add("scope")
			return fixture.scope, nil
		},
		BootID: func() (string, error) {
			return "test-boot", nil
		},
		StartWorker:          fixture.worker.Start,
		WaitWorker:           fixture.worker.Wait,
		AbortWorker:          fixture.worker.Abort,
		KillUnwaitedWorker:   fixture.worker.KillUnwaited,
		AwaitWorkerAbsent:    fixture.worker.AwaitAbsent,
		AwaitWorkerPIDVacant: fixture.worker.AwaitPIDVacant,
		ObserveWorker: func(*exec.Cmd) (processidentity.ProcessRef, error) {
			return processidentity.NewProcessRef(workerfixture.PID, "worker-start-token")
		},
		CleanupTimeout: time.Second,
		FinalizationBackoff: func(ctx context.Context, delay time.Duration) error {
			fixture.timeline.AddBackoff(delay)
			return guardianbackoff.Wait(ctx, delay)
		},
		Now: func() time.Time {
			fixture.nowMu.Lock()
			defer fixture.nowMu.Unlock()
			return fixture.now
		},
	}
}

func startLifetimeGuardianTestRun(
	t *testing.T,
	fixture *lifetimeGuardianTestFixture,
	runContext context.Context,
	options guardiansetup.Options,
) {
	t.Helper()
	guardian, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	fixture.guardian = guardian
	fixture.client, err = guardianwire.New(fixture.clientConn)
	if err != nil {
		t.Fatal(err)
	}
	fixture.runDone = make(chan error, 1)
	fixture.runExited = make(chan struct{})
	go func() {
		fixture.runDone <- guardian.Run(runContext)
		close(fixture.runExited)
	}()
	t.Cleanup(func() {
		fixture.worker.Release()
		close(fixture.cleanupRelease)
		if err := fixture.client.Close(); err != nil {
			t.Errorf("close client: %v", err)
		}
		if err := fixture.serverConn.Close(); err != nil {
			t.Errorf("close server connection: %v", err)
		}
		select {
		case <-fixture.runExited:
		case <-time.After(options.CleanupTimeout + lifetimeGuardianCleanupWatchdogMargin):
			t.Error("lifetime guardian test fixture did not stop during cleanup")
			// Retain fixture ownership until Run exits. Returning here would let
			// later cleanups mutate or close the store while the guardian uses it.
			<-fixture.runExited
		}
	})
}

func matchingLifetimeGuardianTestRegistration(options *guardiansetup.Options, scopeID string) *lifetimerecord.LifetimeRegistrationRecord {
	return &lifetimerecord.LifetimeRegistrationRecord{
		RootID:    guardianrecordfixture.RootID,
		TaskID:    guardianrecordfixture.TaskID,
		OwnerKind: options.OwnerKind,
		ScopeKind: string(lifetimebackend.KindProcessGroup),
		Assurance: string(lifetimebackend.AssuranceCooperative),
		ScopeID:   scopeID,
		BootID:    "test-boot",
		Deadline:  options.Deadline.UTC().Format(time.RFC3339Nano),
	}
}

func lifetimeGuardianTestRecordsFromOptions(t *testing.T, options *guardiansetup.Options) *guardianrecordfixture.Journal {
	t.Helper()
	records, ok := options.Records.(*guardianrecordfixture.Journal)
	if !ok {
		t.Fatal("guardian test options do not contain test records")
	}
	return records
}
