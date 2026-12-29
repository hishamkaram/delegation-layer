package guardian

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	guardianrecordfixture "github.com/hishamkaram/delegation-layer/internal/guardian/internal/recordfixture"
	guardianregistration "github.com/hishamkaram/delegation-layer/internal/guardian/internal/registration"
	guardiantimeline "github.com/hishamkaram/delegation-layer/internal/guardian/internal/testsupport/timeline"
	guardianwire "github.com/hishamkaram/delegation-layer/internal/guardian/internal/wire"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeplacement "github.com/hishamkaram/delegation-layer/internal/task/lifetime/placement"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func lifetimeGuardianTestPlacement(fill string) *lifetimeplacement.LifetimeCustodyPlacement {
	return &lifetimeplacement.LifetimeCustodyPlacement{
		Version:  lifetimeplacement.LifetimeCustodyPlacementVersion,
		PoolRoot: "/var/lib/delegate/pool",
		PoolID:   strings.Repeat(fill, 64),
	}
}

func newLifetimeGuardianPlacementFixture(
	t *testing.T,
	configure func(*guardiansetup.Options, *guardianrecordfixture.Journal),
) *lifetimeGuardianTestFixture {
	t.Helper()
	return newLifetimeGuardianTestFixtureWithOptions(t, nil, lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative, nil, nil,
		func(options *guardiansetup.Options) {
			records := lifetimeGuardianTestRecordsFromOptions(t, options)
			if configure != nil {
				configure(options, records)
			}
		})
}

func completeLifetimeGuardianPlacementRun(t *testing.T, f *lifetimeGuardianTestFixture) {
	t.Helper()
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("run: %v", err)
	}
}

func requireLifetimeGuardianPlacement(t *testing.T, label string, got, want *lifetimeplacement.LifetimeCustodyPlacement) {
	t.Helper()
	if !guardianregistration.SamePlacement(got, want) {
		t.Fatalf("%s placement = %+v, want %+v", label, got, want)
	}
}

func TestLifetimeGuardianRegistersWithoutPlacementAfterIntentBeforeScope(t *testing.T) {
	f := newLifetimeGuardianPlacementFixture(t, nil)
	completeLifetimeGuardianPlacementRun(t, f)
	guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "acquire", "intent", "scope", "registration", "worker-start")
	facts := f.records.RegistrationFactsSnapshot()
	if len(facts) != 1 {
		t.Fatalf("registration writes = %d, want 1", len(facts))
	}
	requireLifetimeGuardianPlacement(t, "registered", facts[0].CustodyPlacement, nil)
	requireLifetimeGuardianPlacement(t, "guardian", f.guardian.placement, nil)
}

func TestLifetimeGuardianPassesFreshPlacementOnEveryRegistrationWrite(t *testing.T) {
	wantErr := errors.New("registration acknowledgement failed")
	want := lifetimeGuardianTestPlacement("a")
	f := newLifetimeGuardianPlacementFixture(t, func(options *guardiansetup.Options, records *guardianrecordfixture.Journal) {
		existing := matchingLifetimeGuardianTestRegistration(options, "test-scope")
		existing.CustodyPlacement = want.Clone()
		records.Configure(func(script *guardianrecordfixture.Script) {
			script.ExistingRegistration = existing
			script.RegistrationErrors = []error{wantErr, nil}
			script.RegistrationCommitOnError = true
		})
	})
	if err := f.waitRun(t); !errors.Is(err, wantErr) {
		t.Fatalf("Run error = %v, want registration acknowledgement failure", err)
	}
	facts := f.records.RegistrationFactsSnapshot()
	if len(facts) != 2 {
		t.Fatalf("registration writes = %d, want write plus acknowledgement", len(facts))
	}
	for index, fact := range facts {
		requireLifetimeGuardianPlacement(t, "registration write", fact.CustodyPlacement, want)
		if fact.CustodyPlacement == f.guardian.placement {
			t.Fatalf("registration write %d passed the guardian's own placement", index)
		}
	}
	if facts[0].CustodyPlacement == facts[1].CustodyPlacement {
		t.Fatal("registration writes shared one placement pointer")
	}
	if got := f.records.TerminationCauses(); len(got) != 1 || got[0] != lifetimerecord.LifetimeTerminationRecovery {
		t.Fatalf("acknowledged registration termination = %v, want recovery", got)
	}
	if start, _ := f.worker.Counts(); start != 0 {
		t.Fatalf("worker starts after registration failure = %d, want 0", start)
	}
}

func TestLifetimeGuardianExistingRegistrationPlacementIsPreserved(t *testing.T) {
	for _, tc := range []struct {
		name     string
		existing *lifetimeplacement.LifetimeCustodyPlacement
	}{
		{name: "populated", existing: lifetimeGuardianTestPlacement("a")},
		{name: "nil"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLifetimeGuardianPlacementFixture(t, func(options *guardiansetup.Options, records *guardianrecordfixture.Journal) {
				existing := matchingLifetimeGuardianTestRegistration(options, "test-scope")
				existing.CustodyPlacement = tc.existing.Clone()
				records.Configure(func(script *guardianrecordfixture.Script) {
					script.ExistingRegistration = existing
				})
			})
			completeLifetimeGuardianPlacementRun(t, f)
			facts := f.records.RegistrationFactsSnapshot()
			if len(facts) != 1 {
				t.Fatalf("registration writes = %d, want 1", len(facts))
			}
			requireLifetimeGuardianPlacement(t, "rewritten", facts[0].CustodyPlacement, tc.existing)
			requireLifetimeGuardianPlacement(t, "guardian", f.guardian.placement, tc.existing)
		})
	}
}

func TestLifetimeGuardianCanceledPlacementReadCreatesNoScope(t *testing.T) {
	runContext, cancel := context.WithCancel(t.Context())
	defer cancel()
	f := newLifetimeGuardianTestFixtureWithOptionsAndContext(t, runContext, lifetimeGuardianScenarioDeadline(t, lifetimeGuardianScenarioBudget), nil, lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative, nil, nil, func(options *guardiansetup.Options) {
			options.Records = cancelPlacementReadRecords{Journal: lifetimeGuardianTestRecordsFromOptions(t, options), cancel: cancel}
		})
	if err := f.waitRun(t); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run error = %v, want cancellation", err)
	}
	requireLifetimeGuardianNoScope(t, f)
	guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "acquire", "intent", "release")
}

type cancelPlacementReadRecords struct {
	*guardianrecordfixture.Journal
	cancel context.CancelFunc
}

func (r cancelPlacementReadRecords) ReadLifetimeRegistrationContext(ctx context.Context) (*lifetimerecord.LifetimeRegistrationRecord, error) {
	r.cancel()
	return r.Journal.ReadLifetimeRegistrationContext(ctx)
}

// The reader may retain its record. The resolver must take its own placement
// snapshot even when the reader itself does not clone.
func TestLifetimeGuardianPlacementClonesRegistrationReaderResult(t *testing.T) {
	want := lifetimeGuardianTestPlacement("a")
	registration := &lifetimerecord.LifetimeRegistrationRecord{CustodyPlacement: want.Clone()}
	g := &Guardian{options: guardiansetup.Options{Records: placementReaderRecords{registration: registration}}}
	placement, err := g.resolvePlacement(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if placement == registration.CustodyPlacement {
		t.Fatal("resolved placement aliases the registration reader's result")
	}
	registration.CustodyPlacement.PoolID = strings.Repeat("f", 64)
	requireLifetimeGuardianPlacement(t, "resolved snapshot", placement, want)
}

type placementReaderRecords struct {
	guardiansetup.Records
	registration *lifetimerecord.LifetimeRegistrationRecord
}

func (r placementReaderRecords) ReadLifetimeRegistrationContext(context.Context) (*lifetimerecord.LifetimeRegistrationRecord, error) {
	return r.registration, nil
}

func requireLifetimeGuardianNoScope(t *testing.T, f *lifetimeGuardianTestFixture) {
	t.Helper()
	if events := f.timeline.Snapshot(); guardiantimeline.Index(events, "scope") >= 0 {
		t.Fatalf("refused placement created a scope: %v", events)
	}
	if facts := f.records.RegistrationFactsSnapshot(); len(facts) != 0 {
		t.Fatalf("refused placement wrote %d registrations", len(facts))
	}
	if start, wait := f.worker.Counts(); start != 0 || wait != 0 {
		t.Fatalf("refused placement worker calls = start %d wait %d", start, wait)
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 0 || release != 0 {
		t.Fatalf("refused placement disposal = destroy %d release %d, want 0/0", destroy, release)
	}
}

func TestLifetimeGuardianRegistrationPreReadFaultCreatesNoScope(t *testing.T) {
	readErr := errors.New("registration read failed")
	markedAbsence := errors.Join(taskfault.ErrIdentityMismatch, os.ErrNotExist)
	for _, tc := range []struct {
		name      string
		configure func(*guardianrecordfixture.Journal)
		want      error
	}{
		{name: "read fault", configure: func(r *guardianrecordfixture.Journal) {
			r.Configure(func(script *guardianrecordfixture.Script) {
				script.RegistrationReadErr = readErr
			})
		}, want: readErr},
		{name: "marked absence", configure: func(r *guardianrecordfixture.Journal) {
			r.Configure(func(script *guardianrecordfixture.Script) {
				script.RegistrationReadErr = markedAbsence
			})
		}, want: taskfault.ErrIdentityMismatch},
		{name: "nil record", configure: func(r *guardianrecordfixture.Journal) {
			r.Configure(func(script *guardianrecordfixture.Script) {
				script.RegistrationReadNil = true
			})
		}, want: task.ErrEvidenceFault},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLifetimeGuardianPlacementFixture(t, func(_ *guardiansetup.Options, records *guardianrecordfixture.Journal) {
				tc.configure(records)
			})
			if err := f.waitRun(t); !errors.Is(err, tc.want) {
				t.Fatalf("Run error = %v, want %v", err, tc.want)
			}
			requireLifetimeGuardianNoScope(t, f)
		})
	}
}

// A registration that names this exact native scope publishes it, whatever
// its placement. The guardian keeps it resident: no disposal, no adoption or
// acknowledgement of the foreign placement, no worker, no termination record.
func TestLifetimeGuardianForeignPlacementKeepsRegisteredScopeResident(t *testing.T) {
	writeErr := errors.New("registration write failed")
	for _, tc := range []struct {
		name     string
		writeErr error
		want     error
	}{
		{name: "post-write readback", want: guardiansetup.ErrInvalid},
		{name: "ambiguous write", writeErr: writeErr, want: writeErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testLifetimeGuardianForeignPlacementResident(t, tc.writeErr, tc.want)
		})
	}
}

func testLifetimeGuardianForeignPlacementResident(t *testing.T, writeErr, want error) {
	t.Helper()
	var own *lifetimeplacement.LifetimeCustodyPlacement
	retryEntered, retryRelease := make(chan struct{}), make(chan struct{})
	var retryOnce sync.Once
	f := newLifetimeGuardianPlacementFixture(t, func(options *guardiansetup.Options, records *guardianrecordfixture.Journal) {
		records.Configure(func(script *guardianrecordfixture.Script) {
			script.RegistrationPlacement = lifetimeGuardianTestPlacement("b")
			script.RegistrationErr = writeErr
			script.RegistrationCommitOnError = true
		})
		options.FinalizationBackoff = func(ctx context.Context, _ time.Duration) error {
			retryOnce.Do(func() { close(retryEntered) })
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-retryRelease:
				// Resolve the fault so the resident retry can finish.
				records.Configure(func(script *guardianrecordfixture.Script) {
					script.RegistrationPlacement = nil
					script.RegistrationErr = nil
					script.ExistingRegistration.CustodyPlacement = own.Clone()
				})
				return nil
			}
		}
	})
	select {
	case err := <-f.runDone:
		t.Fatalf("guardian returned while a foreign placement named its scope: %v", err)
	case <-retryEntered:
	case <-time.After(hanglimit.Duration):
		t.Fatal("guardian did not keep the registered scope in its resident retry")
	}
	requireLifetimeGuardianResidentScope(t, f)
	close(retryRelease)
	err := f.waitRun(t)
	if !errors.Is(err, want) || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("Run error = %v, want %v and evidence fault", err, want)
	}
	if got := f.records.TerminationCauses(); len(got) != 1 || got[0] != lifetimerecord.LifetimeTerminationRecovery {
		t.Fatalf("resolved registration termination = %v, want recovery", got)
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 1 || release != 1 {
		t.Fatalf("resolved registration disposal = destroy %d release %d, want 1/1", destroy, release)
	}
}

// requireLifetimeGuardianResidentScope proves the scope is retained without
// acknowledgement, termination, worker, or released authority.
func requireLifetimeGuardianResidentScope(t *testing.T, f *lifetimeGuardianTestFixture) {
	t.Helper()
	if destroy, release := f.scope.DisposalCounts(); destroy != 0 || release != 0 {
		t.Fatalf("foreign placement disposal = destroy %d release %d, want 0/0", destroy, release)
	}
	if facts := f.records.RegistrationFactsSnapshot(); len(facts) != 1 {
		t.Fatalf("registration writes before resolution = %d, want no acknowledgement", len(facts))
	}
	if got := f.records.TerminationCauses(); len(got) != 0 {
		t.Fatalf("foreign placement published termination: %v", got)
	}
	if events := f.timeline.Snapshot(); guardiantimeline.Index(events, "worker-start") >= 0 || guardiantimeline.Index(events, "release") >= 0 {
		t.Fatalf("foreign placement started a worker or released authority: %v", events)
	}
}

func TestLifetimeGuardianDifferentNativeScopeWithPlacementStillDisposes(t *testing.T) {
	wantErr := errors.New("registration write failed")
	placement := lifetimeGuardianTestPlacement("a")
	f := newLifetimeGuardianPlacementFixture(t, func(options *guardiansetup.Options, records *guardianrecordfixture.Journal) {
		records.Configure(func(script *guardianrecordfixture.Script) {
			script.RegistrationErr = wantErr
		})
		create := options.ScopeFactory
		options.ScopeFactory = func(plan lifetimeplan.Plan) (guardiansetup.Scope, error) {
			foreign := matchingLifetimeGuardianTestRegistration(options, "different-scope")
			foreign.CustodyPlacement = placement.Clone()
			records.SetExistingRegistration(foreign)
			return create(plan)
		}
	})
	err := f.waitRun(t)
	if !errors.Is(err, wantErr) || !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("Run error = %v, want write failure and identity mismatch", err)
	}
	if got := f.records.TerminationCauses(); len(got) != 0 {
		t.Fatalf("different native registration published termination: %v", got)
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 1 || release != 1 {
		t.Fatalf("different native registration disposal = destroy %d release %d, want 1/1", destroy, release)
	}
	guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "intent", "scope", "registration", "scope-destroy", "scope-release", "release")
}

func TestLifetimeGuardianScopeCollisionKeepsNewRegistrationUnplaced(t *testing.T) {
	for _, terminal := range []bool{false, true} {
		name := "retry"
		if terminal {
			name = "terminal recovery"
		}
		t.Run(name, func(t *testing.T) {
			testLifetimeGuardianScopeCollisionPlacement(t, terminal)
		})
	}
}

func testLifetimeGuardianScopeCollisionPlacement(t *testing.T, terminal bool) {
	t.Helper()
	scopeCalls := 0
	f := newLifetimeGuardianPlacementFixture(t, func(options *guardiansetup.Options, records *guardianrecordfixture.Journal) {
		create := options.ScopeFactory
		options.ScopeFactory = func(plan lifetimeplan.Plan) (guardiansetup.Scope, error) {
			scopeCalls++
			if scopeCalls == 1 {
				return nil, scopeerr.ErrScopeExists
			}
			return create(plan)
		}
		options.ReconcileOwned = func(context.Context) error {
			if terminal {
				registration, termination, wait := guardianrecordfixture.Closed(t, records.OwnerKind())
				records.Configure(func(script *guardianrecordfixture.Script) {
					script.ExistingRegistration, script.ExistingTermination, script.ExistingCompletion = registration, termination, wait
				})
			}
			return nil
		}
	})
	if terminal {
		if err := f.waitRun(t); !errors.Is(err, task.ErrTerminalTask) {
			t.Fatalf("Run error = %v, want terminal task after recovery", err)
		}
		if start, wait := f.worker.Counts(); start != 0 || wait != 0 || scopeCalls != 1 {
			t.Fatalf("terminal recovery relaunched: scope %d start %d wait %d", scopeCalls, start, wait)
		}
	} else {
		completeLifetimeGuardianPlacementRun(t, f)
		facts := f.records.RegistrationFactsSnapshot()
		if scopeCalls != 2 || len(facts) != 1 {
			t.Fatalf("collision retry = scope calls %d registrations %d, want 2/1", scopeCalls, len(facts))
		}
		requireLifetimeGuardianPlacement(t, "registered", facts[0].CustodyPlacement, nil)
	}
}

func TestWorkspaceGuardianRegistersWithoutPlacement(t *testing.T) {
	var operation *taskdir.ControlLifetime
	f := newLifetimeGuardianTestFixtureWithOptions(t, nil, lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative, nil, nil,
		func(options *guardiansetup.Options) {
			operation = newGuardianCapacityControlLifetime(t, options)
		})
	// The registration is durable before the worker starts; fixture cleanup
	// owns the rest of the run.
	select {
	case <-f.worker.WaitEntered():
	case err := <-f.runDone:
		t.Fatalf("workspace guardian returned before starting its worker: %v", err)
	case <-time.After(hanglimit.Duration):
		t.Fatal("workspace guardian did not start its worker")
	}
	registration, err := operation.ReadLifetimeRegistrationContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if registration.CustodyPlacement != nil || f.guardian.placement != nil {
		t.Fatalf("workspace registration placement = %+v, guardian %+v; want nil", registration.CustodyPlacement, f.guardian.placement)
	}
}
