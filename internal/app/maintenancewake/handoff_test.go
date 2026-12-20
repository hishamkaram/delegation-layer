package maintenancewake_test

import (
	"errors"
	"testing"

	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/maintenancewake"
	wakefixture "github.com/hishamkaram/delegation-layer/internal/app/maintenancewake/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/custodycase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/handofflaunch"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/launchscope"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
)

// handoffFaultCase is one fault an ordinary private guardian's handoff must
// report without removing a view. prepare, when set, injects the fault and
// returns the step that restores the fixture before views are observed.
// launchErr is the recorded launcher's result.
type handoffFaultCase struct {
	name      string
	prepare   func(*testing.T, custodycase.Turn, *pueue.Options) (restore func())
	launchErr error
	want      []error
	wake      bool
	launched  bool
}

func unchangedHandoffFixture() {}

// TestGuardianCustodyHandoffReportsFaultsWithoutReleasing: a pending check
// fault is returned beside one conservative wake and launch; a wake fault
// launches nothing; a launch fault and a missing executable or launcher keep
// the wake and report that no owner started. No row removes a view.
func TestGuardianCustodyHandoffReportsFaultsWithoutReleasing(t *testing.T) {
	launchErr := errors.New("launch refused")
	for _, fault := range []handoffFaultCase{
		{name: "missing pool", wake: true, launched: true, prepare: func(t *testing.T, run custodycase.Turn, _ *pueue.Options) func() {
			return custodyfixture.MovePool(t, run.Registration.CustodyPlacement)
		}},
		{name: "substituted pool", wake: true, launched: true, prepare: func(t *testing.T, run custodycase.Turn, _ *pueue.Options) func() {
			return custodyfixture.SubstitutePool(t, run.Registration.CustodyPlacement)
		}},
		{name: "wake publication fault", want: []error{queueprotocol.ErrConfiguration}, prepare: func(t *testing.T, run custodycase.Turn, _ *pueue.Options) func() {
			wakefixture.FailedPass(t, run.Root(), ^uint64(0))
			return unchangedHandoffFixture
		}},
		{name: "launch fault", launchErr: launchErr, want: []error{launchErr, maintenancewake.ErrNotStarted}, wake: true, launched: true},
		{name: "missing executable", want: []error{maintenancewake.ErrNotStarted}, wake: true, prepare: func(_ *testing.T, _ custodycase.Turn, options *pueue.Options) func() {
			options.ControlOwnerExecutable = ""
			return unchangedHandoffFixture
		}},
	} {
		t.Run(fault.name, func(t *testing.T) { runHandoffFaultCase(t, fault) })
	}
}

// runHandoffFaultCase runs one fault against a closed private lifetime with a
// bound view and requires its reported causes, retained views, launch and wake.
func runHandoffFaultCase(t *testing.T, fault handoffFaultCase) {
	t.Helper()
	run := custodycase.New(t, lifetimerecord.LifetimeTerminationCompleted, true)
	launches := handofflaunch.New(nil, fault.launchErr)
	environment := handofflaunch.Captured()
	options := launchscope.OptionsForEnvironment(launches.Options(), environment)
	restore := unchangedHandoffFixture
	if fault.prepare != nil {
		restore = fault.prepare(t, run, &options)
	}
	before := wakefixture.Read(t, run.Root())
	err := maintenancewake.HandOffGuardian(run.Root(), run.Task, options)
	restore()
	if err == nil {
		t.Fatal("a handoff fault was not reported")
	}
	for _, want := range fault.want {
		if !errors.Is(err, want) {
			t.Fatalf("handoff fault = %v, want %v", err, want)
		}
	}
	if !custodyfixture.Pending(t, run.Registration) {
		t.Fatal("a handoff fault removed views")
	}
	if fault.launched {
		launches.RequireOnce(t, run.Root())
	} else {
		launches.RequireNone(t)
	}
	if fault.wake {
		wakefixture.RequireFull(t, run.Root(), before)
	} else {
		wakefixture.RequireUnchanged(t, run.Root(), before, "a failed wake publication")
	}
}
