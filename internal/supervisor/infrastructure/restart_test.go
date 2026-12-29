package infrastructure

import (
	"context"
	"errors"
	"maps"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerrpc"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/restartfixture"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restarthistory"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestRuntimeRestartReferenceReadsExactPinnedIntent(t *testing.T) {
	j, lease := journalFixture(t)
	intent := journalIntent(t, j, 1)
	requireJournalPut(t, j, lease, intent)
	startup, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	reference := infrarestart.RuntimeRestartReference{RootID: j.pin.RootID(), Startup: startup}
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), j.pin.Root(), predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	before := producerBudgetTree(t, j.pin.Root())
	if err = restarthistory.ValidateRuntimeRestartReference(t.Context(), reader, reference); err != nil {
		t.Fatal(err)
	}
	for _, changed := range []infrarestart.RuntimeRestartReference{
		{RootID: strings.Repeat("f", 32), Startup: startup},
		{RootID: reference.RootID, Startup: infrastartup.StartupReference{Sequence: startup.Sequence, Epoch: startup.Epoch, IntentSHA256: strings.Repeat("f", 64)}},
	} {
		if err = restarthistory.ValidateRuntimeRestartReference(t.Context(), reader, changed); !errors.Is(err, infraorigin.ErrIdentity) {
			t.Fatalf("foreign/changed startup accepted: %v", err)
		}
	}
	if !maps.Equal(before, producerBudgetTree(t, j.pin.Root())) {
		t.Fatal("passive reference validation changed root state")
	}
}

func TestRuntimeRestartOwnerProducerRefusedBeforeRootEffects(t *testing.T) {
	f := producerFixture(t)
	request := f.request
	request.Initial = infrastartup.InitialOperation{Kind: infrastartup.InitialRuntimeRestart, RestartFrom: restartfixture.Reference().Startup}
	starts, prepares := 0, 0
	before := producerBudgetTree(t, f.journal.pin.Root())
	source := capturedEstablishment{
		starter: capturedProducerStarter{environment: []string{}, kind: infrastartup.ProducerResident},
		prepare: func(context.Context, *taskdir.Store) (string, error) { prepares++; return f.host.artifacts.Runner, nil },
	}
	attempt, err := establishCaptured(t.Context(), f.journal.store, request, source, producerNative{start: func(*exec.Cmd) error { starts++; return errors.New("unexpected Start") }})
	if attempt != nil || !errors.Is(err, infraprotocol.ErrOwnerRequest) || starts != 0 || prepares != 0 {
		t.Fatalf("owner producer reached acceptance: attempt=%v starts=%d prepares=%d err=%v", attempt != nil, starts, prepares, err)
	}
	if !maps.Equal(before, producerBudgetTree(t, f.journal.pin.Root())) {
		t.Fatal("refused owner producer changed target state")
	}
	server := &ownerServer{}
	_, err = server.prepareOtherRoot(t.Context(), acceptedOwnerWork{request: ownerframe.OwnerRequest{Initial: request.Initial}})
	if !errors.Is(err, infraprotocol.ErrOwnerRequest) {
		t.Fatalf("other-root producer bypassed outside requirement: %v", err)
	}
}

func TestRuntimeRestartUnsupportedResidentRefusedBeforeContact(t *testing.T) {
	f := newOwnerContactFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	before := producerBudgetTree(t, f.journal.pin.Root())
	_, _, err := ownerrpc.Select(ctx, f.reader, ownerframe.OwnerRuntimeRestart, f.auth.Request.Owner)
	if !errors.Is(err, infraprotocol.ErrOwnerIncompatible) {
		t.Fatalf("legacy resident was contacted for restart: %v", err)
	}
	if !maps.Equal(before, producerBudgetTree(t, f.journal.pin.Root())) {
		t.Fatal("unsupported restart changed state")
	}
}

func TestRuntimeRestartPreflightIsBoundReadOnlyAndSanitizesFault(t *testing.T) {
	for _, fault := range []bool{false, true} {
		t.Run(map[bool]string{false: "custody", true: "unknown on fault"}[fault], func(t *testing.T) {
			exerciseRuntimeRestartPreflight(t, fault)
		})
	}
}

func exerciseRuntimeRestartPreflight(t *testing.T, fault bool) {
	t.Helper()
	var calls atomic.Int32
	f := newOwnerServerFixture(t, &ownerServerTestHost{preflight: func(_ context.Context, operation Operation, selected infralaunch.LaunchContext, wait DaemonWaitOwner) (infrarestart.RuntimeRestartCustody, error) {
		calls.Add(1)
		inputs := operation.Intent().Inputs
		if inputs.Context.ValidateContext(selected, inputs.Root, inputs.RootID) != nil || wait == nil {
			t.Error("preflight lost recorded context or exact resident registry")
		}
		if fault {
			return infrarestart.RuntimeRestartCustodyAvailable, errors.New("private preflight diagnostic")
		}
		return infrarestart.RuntimeRestartCustodyAvailable, nil
	}})
	f.start()
	before := producerBudgetTree(t, f.root)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	owner := f.request(t, ownerframe.OwnerStatus).Owner
	observed, err := infraclient.ReadRuntimeRestartPreflight(ctx, contextPassiveReader(t, f.entry.journal), owner)
	want := infrarestart.RuntimeRestartCustodyAvailable
	if fault {
		want = infrarestart.RuntimeRestartCustodyUnknown
	}
	if (err != nil) != fault || observed.Validate() != nil || observed.From != (infrarestart.RuntimeRestartReference{RootID: f.entry.operation.Intent().Inputs.RootID, Startup: owner}) || observed.Custody != want || calls.Load() != 1 {
		t.Fatalf("preflight lost exact dated custody: %+v calls=%d err=%v", observed, calls.Load(), err)
	}
	if err != nil && strings.Contains(err.Error(), "private preflight diagnostic") {
		t.Fatal("wire exposed private host diagnostic")
	}
	if !maps.Equal(before, producerBudgetTree(t, f.root)) {
		t.Fatal("passive preflight changed root records or started work")
	}
}

func TestRuntimeRestartPreflightLegacyCapabilityRefusesBeforeContact(t *testing.T) {
	f := newOwnerContactFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	before := producerBudgetTree(t, f.journal.pin.Root())
	if observed, err := infraclient.ReadRuntimeRestartPreflight(ctx, f.reader, f.auth.Request.Owner); !errors.Is(err, infraprotocol.ErrOwnerIncompatible) || observed != (infrarestart.RuntimeRestartPreflight{}) {
		t.Fatalf("legacy owner was probed through unsupported protocol: %+v %v", observed, err)
	}
	if !maps.Equal(before, producerBudgetTree(t, f.journal.pin.Root())) {
		t.Fatal("unsupported preflight changed root")
	}
	requireNoOwnerContactConnection(t, f.auth.Listener)
}

func TestRuntimeRestartPreflightRejectsForeignContextBeforeHost(t *testing.T) {
	var calls atomic.Int32
	f := newOwnerServerFixture(t, &ownerServerTestHost{preflight: func(context.Context, Operation, infralaunch.LaunchContext, DaemonWaitOwner) (infrarestart.RuntimeRestartCustody, error) {
		calls.Add(1)
		return infrarestart.RuntimeRestartCustodyAvailable, nil
	}})
	selected := f.birthContext(t)
	selected.ControlEnvironment = append(selected.ControlEnvironment, "FOREIGN_CONTEXT=selected")
	reference, _, err := f.entry.journal.stageContext(t.Context(), selected)
	if err != nil {
		t.Fatal(err)
	}
	request := f.request(t, ownerframe.OwnerRuntimeRestartPreflight)
	request.Context = reference
	f.start()
	connection := f.dial(t)
	if err = ownerframe.WriteOwnerFrame(connection, request); err != nil {
		t.Fatal(err)
	}
	reply := readServerReply(t, connection)
	if reply.Code != ownerframe.OwnerRefused || reply.RestartPreflight != (infrarestart.RuntimeRestartPreflight{}) || calls.Load() != 0 {
		t.Fatalf("foreign preflight context reached Host: calls=%d reply=%+v", calls.Load(), reply)
	}
}

func TestRuntimeRestartHostRefusesReadyDispositionBeforeReady(t *testing.T) {
	for _, phase := range []infrarestart.RuntimeRestartPhase{infrarestart.RuntimeRestartDaemonClosed, infrarestart.RuntimeRestartRequested} {
		t.Run(string(phase), func(t *testing.T) {
			f := newOwnerServerFixture(t, &ownerServerTestHost{restart: func(_ context.Context, _ Operation, _ infralaunch.LaunchContext, from infrastartup.StartupReference, _ ResidentGuards, _ DaemonWaitOwner) (infradisposition.Disposition, infrarestart.RuntimeRestartReport, error) {
				var cause error
				if phase == infrarestart.RuntimeRestartRequested {
					cause = infraprotocol.ErrOwnerBusy
				}
				return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, infrarestart.RuntimeRestartReport{From: from, Phase: phase}, cause
			}})
			request := f.request(t, ownerframe.OwnerRuntimeRestart)
			request.RestartFrom = request.Owner
			work := acceptedOwnerWork{request: request, operation: f.entry.operation, selected: f.birthContext(t), selectedReference: f.entry.operation.defaultContextReference()}
			outcome, err := f.server.executePreparation(t.Context(), work)
			if !errors.Is(err, infraorigin.ErrIdentity) || outcome != (infrapreparation.PreparationOutcome{}) {
				t.Fatalf("host ready disposition escaped before ready: phase=%s outcome=%+v err=%v", phase, outcome, err)
			}
		})
	}
}

func TestRuntimeRestartHostRefusesReadyDispositionWithoutReport(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{restart: func(context.Context, Operation, infralaunch.LaunchContext, infrastartup.StartupReference, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, infrarestart.RuntimeRestartReport, error) {
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, infrarestart.RuntimeRestartReport{}, nil
	}})
	request := f.request(t, ownerframe.OwnerRuntimeRestart)
	request.RestartFrom = request.Owner
	work := acceptedOwnerWork{request: request, operation: f.entry.operation, selected: f.birthContext(t), selectedReference: f.entry.operation.defaultContextReference()}
	outcome, err := f.server.executePreparation(t.Context(), work)
	if !errors.Is(err, infraorigin.ErrIdentity) || outcome != (infrapreparation.PreparationOutcome{}) {
		t.Fatalf("host ready disposition escaped without restart report: outcome=%+v err=%v", outcome, err)
	}
}
