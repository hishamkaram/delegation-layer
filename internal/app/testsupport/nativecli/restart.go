package nativecli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/ownerretry"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/restartreply"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"

	"github.com/hishamkaram/delegation-layer/internal/app/runtimerestart"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/ownerstatus"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type runtimeRestartCLIIncarnation struct {
	startup infrarestart.RuntimeRestartReference
	daemon  processidentity.ProcessRef
}

func (f *Fixture) EnsureOwner(t *testing.T, ctx context.Context) {
	t.Helper()
	f.started = true // Own partial initialization before its first effect.
	ready, code, err := f.awaitOwner(t, ctx)
	if err != nil || code != 0 || ready.Status != "owner_ready" || recordid.ValidateRootID(ready.RootID) != nil {
		t.Fatal(diagnostic.OwnerFailure(f.rootID, ready, code, err))
	}
	if f.rootID == "" {
		f.rootID = ready.RootID
		f.pinRoot(t)
	} else if ready.RootID != f.rootID {
		t.Fatal("public ensure-owner changed the original root identity")
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, f.root, predicate.Default())
	if err != nil {
		t.Fatalf("original owner bookkeeping: %s", diagnostic.ErrorClass(err))
	}
	err = errors.Join(f.ensureCleanupStartup(ctx, reader), reader.Close())
	if err != nil {
		t.Fatalf("original owner bookkeeping: %s", diagnostic.ErrorClass(err))
	}
}

// A replacement can serve before its initial preflight finishes. Only the
// original pinned root may follow an explicit repeat, under the same deadline.
func (f *Fixture) awaitOwner(t *testing.T, ctx context.Context) (controlresponse.Envelope, int, error) {
	t.Helper()
	const pollInterval = 250 * time.Millisecond
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return controlresponse.Envelope{}, -1, err
		}
		if f.rootID != "" || f.rootPin != nil {
			if err := f.verifyOwnerRoot(ctx); err != nil {
				return controlresponse.Envelope{}, -1, err
			}
		}
		response, code, err := f.Command(ctx, "ensure-owner")
		if !ownerretry.Repeat(f.rootID, response, code, err) {
			return response, code, err
		}
		if attempt == 0 {
			t.Log("replacement owner preflight pending, repeating ensure-owner on the pinned root")
		}
		select {
		case <-ctx.Done():
			return response, code, ctx.Err()
		case <-time.After(pollInterval):
		}
	}
}

func (f *Fixture) verifyOwnerRoot(ctx context.Context) error {
	if f.rootPin == nil {
		return infraorigin.ErrIdentity
	}
	if err := f.requireDeletionIdentity(); err != nil {
		return prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, f.root, predicate.Default())
	if err != nil {
		return err
	}
	if reader.Root() != f.root || reader.RootID() != f.rootID {
		err = infraorigin.ErrIdentity
	}
	return errors.Join(err, reader.Close(), f.requireDeletionIdentity())
}

func (f *Fixture) Binding(t *testing.T) supervisorref.SupervisorRef {
	t.Helper()
	binding, found, err := bindingrecord.Read(f.root)
	if err != nil || !found || binding.ClientExecutable != f.originalClient || binding.DaemonExecutable != f.originalDaemon {
		t.Fatalf("public CLI did not select original in-place testkit: found=%t err=%v", found, err)
	}
	return binding
}

func (f *Fixture) verifyRestart(t *testing.T, ctx context.Context, original runtimeRestartCLIIncarnation, completed runtimerestart.Response) runtimeRestartCLIIncarnation {
	t.Helper()
	successor, err := infrarestart.ParseRuntimeRestartReference(completed.SuccessorStartup)
	if err != nil || successor.RootID != f.rootID || successor.Startup == original.startup.Startup {
		t.Fatalf("restart did not return an exact new startup: %v", err)
	}
	if current := f.Preflight(t, ctx); current != successor {
		t.Fatal("ready startup differs from passive native custody observation")
	}
	newDaemon := f.ExecutionTarget(t, ctx)
	same, err := processidentity.SameProcess(original.daemon, newDaemon)
	if err != nil || same {
		t.Fatalf("restart reused the predecessor process: same=%t err=%v", same, err)
	}
	f.assertOriginalClosed(t, ctx, original.startup, original.daemon)
	return runtimeRestartCLIIncarnation{startup: successor, daemon: newDaemon}
}

func (f *Fixture) verifyReplay(t *testing.T, ctx context.Context, original, successor runtimeRestartCLIIncarnation) {
	t.Helper()
	// A completed reply may be lost. The same caller-known token must return
	// this receipt, never select the successor as another predecessor.
	replay := f.restart(t, ctx, original.startup)
	token, err := infrarestart.FormatRuntimeRestartReference(successor.startup)
	if err != nil || replay.SuccessorStartup != token || f.Preflight(t, ctx) != successor.startup {
		t.Fatalf("identical restart selected a different successor: %v", err)
	}
	same, err := processidentity.SameProcess(successor.daemon, f.ExecutionTarget(t, ctx))
	if err != nil || !same {
		t.Fatalf("completed replay launched another observed daemon: same=%t err=%v", same, err)
	}
}

func (f *Fixture) pinRoot(t *testing.T) {
	t.Helper()
	var err error
	f.rootPin, err = os.Open(f.root)
	if err != nil {
		t.Fatal(err)
	}
}

func (f *Fixture) rememberStartup(token string) error {
	reference, err := infrarestart.ParseRuntimeRestartReference(token)
	if err != nil || f.rootID != "" && reference.RootID != f.rootID {
		return prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	if !slices.Contains(f.startups, reference.Startup) {
		f.startups = append(f.startups, reference.Startup)
	}
	return nil
}

func (f *Fixture) Preflight(t *testing.T, ctx context.Context) infrarestart.RuntimeRestartReference {
	t.Helper()
	response, code, err := f.Command(ctx, "status", "--runtime-restart")
	control := response.SupervisorControl
	if err != nil || code != 0 || response.RootID != f.rootID || control == nil || control.RuntimeRestart == nil {
		t.Fatalf("public passive restart custody: exit=%d facts=%+v", code, f.preflightFailureFacts(ctx, response, err))
	}
	observed := control.RuntimeRestart
	if observed.Custody != infrarestart.RuntimeRestartCustodyAvailable || observed.ObservedAt == "" || observed.OperationPending {
		t.Fatalf("current resident lacks exact native Wait custody: facts=%+v", f.preflightFailureFacts(ctx, response, nil))
	}
	if err = f.rememberStartup(observed.FromStartup); err != nil {
		t.Fatal(err)
	}
	reference, err := infrarestart.ParseRuntimeRestartReference(observed.FromStartup)
	if err != nil {
		t.Fatal(err)
	}
	return reference
}

// Failure-only facts separate public transport from native target observation.
// Every field is an allowlisted enum/bool; paths, tokens and raw causes stay out.
func (f *Fixture) preflightFailureFacts(ctx context.Context, response controlresponse.Envelope, cause error) runtimeRestartCLIPreflightFacts {
	facts := runtimeRestartCLIPreflightFacts{Platform: runtime.GOOS, PublicCause: diagnostic.ErrorClass(cause), Custody: "missing", OwnerProbe: "reader_unavailable"}
	if control := response.SupervisorControl; control != nil && control.RuntimeRestart != nil {
		facts.Custody = "invalid"
		if custody := control.RuntimeRestart.Custody; custody.Validate() == nil {
			facts.Custody = string(custody)
		}
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, f.root, predicate.Default())
	if err == nil {
		current, probeErr := infraclient.ProbeOwner(ctx, reader)
		facts.KnownOwnerMatches = len(f.startups) > 0 && current == f.startups[len(f.startups)-1]
		facts.OwnerProbe = diagnostic.ErrorClass(errors.Join(probeErr, reader.Close()))
	}
	target, targetErr := pueue.ObservePrivateExecutionTarget(ctx, f.root, pueue.Options{Environment: f.environment})
	facts.TargetCause = diagnostic.ErrorClass(targetErr)
	switch target.State() {
	case pueue.ExecutionTargetUnknown:
		facts.Target = "unknown"
	case pueue.ExecutionTargetAbsent:
		facts.Target = "absent"
	case pueue.ExecutionTargetRunning:
		facts.Target = "running"
	}
	return facts
}

type runtimeRestartCLIPreflightFacts struct {
	Platform, PublicCause, Custody, OwnerProbe, Target, TargetCause string
	KnownOwnerMatches                                               bool
}

func (f *Fixture) ExecutionTarget(t *testing.T, ctx context.Context) processidentity.ProcessRef {
	t.Helper()
	target, err := pueue.ObservePrivateExecutionTarget(ctx, f.root, pueue.Options{Environment: f.environment})
	if err != nil || target.State() != pueue.ExecutionTargetRunning {
		t.Fatalf("public execution target unverified: state=%v err=%v", target.State(), err)
	}
	reference, err := processidentity.NewProcessRef(target.PID(), target.StartToken())
	if err != nil {
		t.Fatal(err)
	}
	return reference
}

func (f *Fixture) restart(t *testing.T, ctx context.Context, original infrarestart.RuntimeRestartReference) runtimerestart.Response {
	t.Helper()
	token, err := infrarestart.FormatRuntimeRestartReference(original)
	if err != nil {
		t.Fatal(err)
	}
	var pendingFacts string
	for range 4 {
		response, code, commandErr := f.Command(ctx, "restart", "--from-startup", token)
		control := response.SupervisorControl
		if commandErr != nil || response.RootID != f.rootID || control == nil || control.RuntimeRestart == nil || control.RuntimeRestart.FromStartup != token {
			t.Fatalf("public exact restart: exit=%d facts=%+v", code, diagnostic.RestartFailure(f.rootID, original, response, commandErr))
		}
		if reportErr := restartreply.Validate(original, *control.RuntimeRestart); reportErr != nil {
			t.Fatalf("public restart report invalid: %v", reportErr)
		}
		if code == 0 && control.State == "restarted" && control.RuntimeRestart.Phase == infrarestart.RuntimeRestartReady {
			return *control.RuntimeRestart
		}
		if code != 3 || control.State != "pending" || control.NextAction != "repeat_same_restart" {
			t.Fatalf("restart did not produce safe same-reference reconciliation: exit=%d state=%s next=%s", code, control.State, control.NextAction)
		}
		pendingFacts = fmt.Sprintf("state=%s phase=%s reason=%s", control.State, control.RuntimeRestart.Phase, control.ReasonCode)
	}
	t.Fatalf("same-reference restart remained pending within its finite workflow: %s", pendingFacts)
	return runtimerestart.Response{}
}

func (f *Fixture) assertOriginalClosed(t *testing.T, ctx context.Context, original infrarestart.RuntimeRestartReference, daemon processidentity.ProcessRef) {
	t.Helper()
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, f.root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	closed, observeErr := ownerstatus.WaitOwnerProcessClosed(ctx, reader, original.Startup)
	closeErr := reader.Close()
	if observeErr != nil || closeErr != nil || closed.ProcessClosure != ownerstatus.OwnerProcessClosed || closed.Startup != original.Startup {
		t.Fatalf("original resident closure unverified: %+v err=%v", closed, errors.Join(observeErr, closeErr))
	}
	if err = processwatch.WaitProcessAbsent(ctx, daemon); err != nil {
		t.Fatalf("original daemon closure unverified: %v", err)
	}
}
