package helperrefresh_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/helperrefresh"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/migrationfixture"

	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/preparationfailure"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/ownerstatus"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// This finite effects fixture owns only call observations. Domain fixtures
// separately prove canonical record checks and the authenticated stop protocol.
type manualMigrationEffects struct {
	test         *testing.T
	context      context.Context
	artifacts    map[infrastartup.StartupReference]infrastartup.Artifacts
	readErr      error
	released     ownerstatus.OwnerStopResult
	releaseErr   error
	replacement  infrapreparation.EstablishedOwner
	establishErr error
	outcome      infrapreparation.PreparationOutcome
	requestErr   error
	closureErr   error
	calls        []string
	requested    []infrapreparation.EstablishedOwner
}

func (f *manualMigrationEffects) record(ctx context.Context, action string, owner infrastartup.StartupReference) {
	f.test.Helper()
	if ctx != f.context {
		f.test.Fatal("migration replaced the caller's shared control context")
	}
	f.calls = append(f.calls, fmt.Sprintf("%s:%d", action, owner.Sequence))
}

func (f *manualMigrationEffects) ReadArtifacts(ctx context.Context, owner infrastartup.StartupReference) (infrastartup.Artifacts, error) {
	f.record(ctx, "read", owner)
	if f.readErr != nil {
		return infrastartup.Artifacts{}, f.readErr
	}
	artifacts, found := f.artifacts[owner]
	if !found {
		return infrastartup.Artifacts{}, infraorigin.ErrIdentity
	}
	return artifacts, nil
}

func (f *manualMigrationEffects) ReleaseServing(ctx context.Context, owner infrastartup.StartupReference) (ownerstatus.OwnerStopResult, error) {
	f.record(ctx, "release", owner)
	return f.released, f.releaseErr
}

func (f *manualMigrationEffects) EstablishReplacement(ctx context.Context) (infrapreparation.EstablishedOwner, error) {
	f.record(ctx, "establish", infrastartup.StartupReference{})
	return f.replacement, f.establishErr
}

func (f *manualMigrationEffects) Request(ctx context.Context, owner infrapreparation.EstablishedOwner) (infrapreparation.PreparationOutcome, error) {
	f.record(ctx, "request", owner.Owner)
	f.requested = append(f.requested, owner)
	return f.outcome, f.requestErr
}

func (f *manualMigrationEffects) WaitProcessClosed(ctx context.Context, owner infrastartup.StartupReference) error {
	f.record(ctx, "wait", owner)
	return f.closureErr
}

func newManualMigrationEffects(t *testing.T) (*manualMigrationEffects, infrapreparation.EstablishedOwner) {
	t.Helper()
	a, b := migrationfixture.Startup(1), migrationfixture.Startup(2)
	return &manualMigrationEffects{
		test: t, context: t.Context(),
		artifacts: map[infrastartup.StartupReference]infrastartup.Artifacts{
			a: {Runner: filepath.Join(t.TempDir(), "missing-a")},
			b: {Runner: applaunch.Executable(t)},
		},
		released:    ownerstatus.OwnerStopResult{Startup: a, State: ownerstatus.OwnerServingReleased, ProcessClosure: ownerstatus.OwnerProcessPending},
		replacement: infrapreparation.EstablishedOwner{Owner: b, InitialResultFor: b},
		outcome: infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationOK, Report: infrapreparation.ManualMigrationReport{
			State: infrapreparation.ManualMigrationMigrated, Legacy: infrapreparation.ManualMigrationLegacyRecovered, Active: infrapreparation.ManualMigrationActiveNone,
		}},
	}, infrapreparation.EstablishedOwner{Owner: a}
}

func TestManualMigrationPreparationContactsAtMostOneOwner(t *testing.T) {
	for _, test := range []struct {
		name        string
		setup       func(*manualMigrationEffects, *infrapreparation.EstablishedOwner) infrastartup.InitialOperation
		calls       []string
		replacement bool
	}{
		{"healthy", func(f *manualMigrationEffects, owner *infrapreparation.EstablishedOwner) infrastartup.InitialOperation {
			f.artifacts[owner.Owner] = infrastartup.Artifacts{Runner: applaunch.Executable(t)}
			return infrastartup.InitialOperation{Kind: infrastartup.InitialMigrateOwn}
		}, []string{"read:1", "request:1"}, false},
		{"newborn initial result", func(_ *manualMigrationEffects, owner *infrapreparation.EstablishedOwner) infrastartup.InitialOperation {
			owner.InitialResultFor = owner.Owner
			return infrastartup.InitialOperation{Kind: infrastartup.InitialMigrateOwn}
		}, []string{"request:1"}, false},
		{"ensure replaces missing helper without waiting for daemon custody", func(f *manualMigrationEffects, _ *infrapreparation.EstablishedOwner) infrastartup.InitialOperation {
			f.outcome.Report = infrapreparation.ManualMigrationReport{}
			return infrastartup.InitialOperation{}
		}, []string{"read:1", "release:1", "establish:0", "request:2"}, true},
		{"explicit ensure replaces missing helper", func(f *manualMigrationEffects, _ *infrapreparation.EstablishedOwner) infrastartup.InitialOperation {
			f.outcome.Report = infrapreparation.ManualMigrationReport{}
			return infrastartup.InitialOperation{Kind: infrastartup.InitialEnsureOwn}
		}, []string{"read:1", "release:1", "establish:0", "request:2"}, true},
		{"recovery unchanged", func(f *manualMigrationEffects, _ *infrapreparation.EstablishedOwner) infrastartup.InitialOperation {
			f.outcome.Report = infrapreparation.ManualMigrationReport{}
			return infrastartup.InitialOperation{Kind: infrastartup.InitialRecoverSaved, Source: infrabinding.SavedBindingSource{
				RootID: strings.Repeat("c", 32), Kind: infrabinding.SavedBindingTaskMetadata, OwnerID: strings.Repeat("d", 32), BindingSHA256: strings.Repeat("e", 64),
			}}
		}, []string{"request:1"}, false},
		{"one replacement initial result", func(_ *manualMigrationEffects, _ *infrapreparation.EstablishedOwner) infrastartup.InitialOperation {
			return infrastartup.InitialOperation{Kind: infrastartup.InitialMigrateOwn}
		}, []string{"read:1", "release:1", "establish:0", "request:2", "wait:1"}, true},
		{"concurrent healthy contact", func(f *manualMigrationEffects, _ *infrapreparation.EstablishedOwner) infrastartup.InitialOperation {
			f.replacement.InitialResultFor = infrastartup.StartupReference{}
			return infrastartup.InitialOperation{Kind: infrastartup.InitialMigrateOwn}
		}, []string{"read:1", "release:1", "establish:0", "read:2", "request:2", "wait:1"}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			effects, owner := newManualMigrationEffects(t)
			initial := test.setup(effects, &owner)
			outcome, err := helperrefresh.Request(t.Context(), initial, owner, effects)
			if err != nil || outcome != effects.outcome || !slices.Equal(effects.calls, test.calls) || len(effects.requested) != 1 {
				t.Fatalf("migration contact changed: calls=%v outcome=%+v err=%v", effects.calls, outcome, err)
			}
			requested := owner
			if test.replacement {
				requested = effects.replacement
			}
			if effects.requested[0] != requested {
				t.Fatalf("initial result selector or exact request owner changed: %+v want %+v", effects.requested[0], requested)
			}
		})
	}
}

func TestManualMigrationPreparationRefusesBeforeWork(t *testing.T) {
	for _, operation := range []infrastartup.InitialOperationKind{infrastartup.InitialMigrateOwn, infrastartup.InitialEnsureOwn, ""} {
		t.Run(string(operation), func(t *testing.T) {
			for _, test := range []struct {
				name  string
				setup func(*manualMigrationEffects)
				want  error
				calls []string
			}{
				{"unreadable artifacts", func(f *manualMigrationEffects) { f.readErr = os.ErrPermission }, os.ErrPermission, []string{"read:1"}},
				{"missing artifacts are not missing helper", func(f *manualMigrationEffects) { f.readErr = os.ErrNotExist }, os.ErrNotExist, []string{"read:1"}},
				{"busy", func(f *manualMigrationEffects) { f.released.State = ownerstatus.OwnerStopBusy }, infraprotocol.ErrOwnerBusy, []string{"read:1", "release:1"}},
				{"unknown contact", func(f *manualMigrationEffects) { f.releaseErr = infraprotocol.ErrOwnerRequest }, infraprotocol.ErrOwnerRequest, []string{"read:1", "release:1"}},
				{"concurrent release loser", func(f *manualMigrationEffects) { f.releaseErr = task.ErrLockBusy }, task.ErrLockBusy, []string{"read:1", "release:1"}},
				{"changed selected owner", func(f *manualMigrationEffects) { f.released.Startup = f.replacement.Owner }, infraorigin.ErrIdentity, []string{"read:1", "release:1"}},
				{"birth fault", func(f *manualMigrationEffects) { f.establishErr = os.ErrPermission }, os.ErrPermission, []string{"read:1", "release:1", "establish:0"}},
				{"concurrent missing owner", func(f *manualMigrationEffects) {
					f.replacement.InitialResultFor = infrastartup.StartupReference{}
					f.artifacts[f.replacement.Owner] = infrastartup.Artifacts{Runner: filepath.Join(t.TempDir(), "missing-o2")}
				}, os.ErrNotExist, []string{"read:1", "release:1", "establish:0", "read:2"}},
			} {
				t.Run(test.name, func(t *testing.T) {
					effects, owner := newManualMigrationEffects(t)
					test.setup(effects)
					_, err := helperrefresh.Request(t.Context(), infrastartup.InitialOperation{Kind: operation}, owner, effects)
					if !errors.Is(err, test.want) || !slices.Equal(effects.calls, test.calls) || len(effects.requested) != 0 {
						t.Fatalf("refusal delivered or repeated work: calls=%v err=%v", effects.calls, err)
					}
				})
			}
		})
	}
}

func TestManualMigrationPreparationWaitsOnlyForMigratedReport(t *testing.T) {
	for _, test := range []struct {
		report infrapreparation.ManualMigrationReport
		wait   bool
	}{
		{infrapreparation.ManualMigrationReport{State: infrapreparation.ManualMigrationBlocked, Legacy: infrapreparation.ManualMigrationLegacyUnknown, Active: infrapreparation.ManualMigrationActivePresent}, false},
		{infrapreparation.ManualMigrationReport{State: infrapreparation.ManualMigrationUnavailable, Legacy: infrapreparation.ManualMigrationLegacyUnknown, Active: infrapreparation.ManualMigrationActiveUnknown}, false},
		{infrapreparation.ManualMigrationReport{State: infrapreparation.ManualMigrationMigrated, Legacy: infrapreparation.ManualMigrationLegacyRecovered, Active: infrapreparation.ManualMigrationActiveNone}, true},
	} {
		t.Run(string(test.report.State), func(t *testing.T) {
			effects, owner := newManualMigrationEffects(t)
			effects.outcome.Condition = infradisposition.PreparationFault
			effects.outcome.Report = test.report
			effects.requestErr = os.ErrPermission
			effects.closureErr = context.DeadlineExceeded
			calls := []string{"read:1", "release:1", "establish:0", "request:2"}
			if test.wait {
				calls = append(calls, "wait:1")
			}
			outcome, err := helperrefresh.Request(t.Context(), infrastartup.InitialOperation{Kind: infrastartup.InitialMigrateOwn}, owner, effects)
			if outcome != effects.outcome || !errors.Is(err, os.ErrPermission) || !slices.Equal(effects.calls, calls) || len(effects.requested) != 1 {
				t.Fatalf("migration error replayed work or lost report: calls=%v outcome=%+v err=%v", effects.calls, outcome, err)
			}
			if test.wait {
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("original A closure failure was lost: %v", err)
				}
			} else if errors.Is(err, context.DeadlineExceeded) {
				t.Fatal("refusal waited for original A while D1 may still be live")
			}
		})
	}
}

func TestManualMigrationReportSurvivesLateCleanupFault(t *testing.T) {
	report := infrapreparation.ManualMigrationReport{
		State: infrapreparation.ManualMigrationMigrated, Legacy: infrapreparation.ManualMigrationLegacyRecovered, Active: infrapreparation.ManualMigrationActiveNone,
	}
	outcome := infrapreparation.PreparationOutcome{
		Condition: infradisposition.PreparationFault, Report: report,
		Failure: (infrastructurehost.Host{}).ClassifyPreparation(os.ErrPermission),
	}
	if err := outcome.Validate(); err != nil {
		t.Fatalf("late cleanup fault invalidated completed report: %v", err)
	}
	if err := preparationfailure.OutcomeError(outcome); !errors.Is(err, infraprotocol.ErrOwnerRequest) || outcome.Report != report {
		t.Fatalf("late cleanup lost completed report or failure: %v", err)
	}
}
