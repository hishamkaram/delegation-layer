package infrastructure

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/bindingfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/exchange"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/wirefixture"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestOwnerServerDispatchesSavedWithSelectedContext(t *testing.T) {
	t.Helper()
	var calls atomic.Int32
	var expected ownerframe.OwnerRequest
	var expectedDeadline time.Time
	check := func(ctx context.Context, op Operation, selected infralaunch.LaunchContext, guards ResidentGuards) {
		calls.Add(1)
		if deadline, finite := ctx.Deadline(); !finite || !deadline.Equal(expectedDeadline) {
			t.Error("handler replaced the exact authenticated deadline")
		}
		if !slices.Equal(selected.ControlEnvironment, []string{"PREPARATION=selected"}) || guards == nil || op.Intent().Inputs.Root != selected.Root {
			t.Error("host did not receive selected own context and resident grants")
		}
	}
	fault := errors.New("cleanup after verified outcome")
	host := &ownerServerTestHost{
		recoverSaved: func(ctx context.Context, op Operation, selected infralaunch.LaunchContext, source infrabinding.SavedBindingSource, guards ResidentGuards, _ DaemonWaitOwner) (infradisposition.Disposition, error) {
			check(ctx, op, selected, guards)
			if source != expected.Source {
				t.Error("saved locator changed")
			}
			return infradisposition.Disposition{Kind: infradisposition.DispositionStarted, Context: expected.Context}, fault
		},
	}
	f := newOwnerServerFixture(t, host)
	selected := contextForJournal(t, f.entry.journal)
	selected.OS = f.birthContext(t).OS
	selected.ControlEnvironment = []string{"PREPARATION=selected"}
	ref, _, err := f.entry.journal.stageContext(t.Context(), selected)
	if err != nil {
		t.Fatal(err)
	}
	expected = f.request(t, ownerframe.OwnerRecoverSaved)
	expected.Context = ref
	expectedDeadline, err = infraprotocol.CanonicalStartupTime(expected.Deadline)
	if err != nil {
		t.Fatal(err)
	}
	expected.Source = infrabinding.SavedBindingSource{RootID: expected.RootID, Kind: infrabinding.SavedBindingTaskMetadata, OwnerID: strings.Repeat("a", 32), BindingSHA256: wirefixture.OwnerWireDigest}
	f.start()
	connection := f.dial(t)
	if err = ownerframe.WriteOwnerFrame(connection, expected); err != nil {
		t.Fatal(err)
	}
	reply := readServerReply(t, connection)
	assertOwnerSavedPreparationReply(t, reply, ref, calls.Load())
}

func assertOwnerSavedPreparationReply(t *testing.T, reply ownerframe.OwnerReply, ref infralaunch.LaunchContextReference, calls int32) {
	t.Helper()
	if calls != 1 || reply.Code != ownerframe.OwnerFault || reply.Disposition != (infradisposition.Disposition{Kind: infradisposition.DispositionStarted, Context: ref}) {
		t.Fatalf("canonical host outcome lost: calls=%d reply=%+v", calls, reply)
	}
}

func TestOwnerServerOtherRootReadsBContextAndRequiresBPreparation(t *testing.T) {
	var calls atomic.Int32
	b := newOwnerServerFixture(t, &ownerServerTestHost{ensure: func(_ context.Context, op Operation, selected infralaunch.LaunchContext, _ infraobservation.DaemonStartGuard, _ DaemonWaitOwner) (infradisposition.Disposition, error) {
		calls.Add(1)
		if selected.Root != op.Intent().Inputs.Root || selected.RootID != op.Intent().Inputs.RootID {
			t.Error("B preparation received a foreign context")
		}
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}})
	b.start()
	a := newOwnerServerFixture(t, &ownerServerTestHost{})
	a.start()
	request := a.request(t, ownerframe.OwnerEnsureOther)
	request.Target = infraorigin.Record{Root: b.root, RootID: b.entry.operation.Intent().Inputs.RootID}
	request.Context = b.entry.operation.defaultContextReference()

	connection := a.dial(t)
	if err := ownerframe.WriteOwnerFrame(connection, request); err != nil {
		t.Fatal(err)
	}
	reply := readServerReply(t, connection)
	if reply.Code != ownerframe.OwnerOK || reply.Startup != b.request(t, ownerframe.OwnerStatus).Owner || reply.Disposition != (infradisposition.Disposition{}) || calls.Load() != 0 {
		t.Fatalf("B establishment ran preparation: calls=%d reply=%+v", calls.Load(), reply)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	outcome, err := infraclient.RequestBoundPreparation(ctx, contextPassiveReader(t, b.entry.journal), reply.Startup, infrapreparation.PreparationRequest{Context: request.Context, InitialResultFor: reply.InitialResultFor})
	if err != nil || outcome.Disposition.Kind != infradisposition.DispositionWarmReuse || calls.Load() != 1 {
		t.Fatalf("direct B preparation failed: calls=%d outcome=%v err=%v", calls.Load(), outcome, err)
	}
}

func TestOwnerServerManualReportSurvivesCleanClassifiedFailure(t *testing.T) {
	for _, cause := range []error{task.ErrLockBusy, infraprotocol.ErrOwnerBusy, infraprotocol.ErrOwnerIncompatible} {
		t.Run(cause.Error(), func(t *testing.T) {
			var calls atomic.Int32
			report := infrapreparation.ManualMigrationReport{State: infrapreparation.ManualMigrationMigrated, Legacy: infrapreparation.ManualMigrationLegacyRecovered, Active: infrapreparation.ManualMigrationActiveNone}
			f := newOwnerServerFixture(t, &ownerServerTestHost{manual: func(context.Context, Operation, infralaunch.LaunchContext, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, error) {
				calls.Add(1)
				return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, report, cause
			}})
			f.start()
			ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
			defer cancel()
			outcome, err := infraclient.RequestBoundPreparation(ctx, contextPassiveReader(t, f.entry.journal), f.request(t, ownerframe.OwnerStatus).Owner, infrapreparation.PreparationRequest{Operation: infrastartup.InitialOperation{Kind: infrastartup.InitialMigrateOwn}, Context: f.entry.operation.defaultContextReference()})
			if outcome.Disposition.Kind != infradisposition.DispositionWarmReuse || outcome.Report != report || outcome.Condition != infradisposition.PreparationFault || err != nil || calls.Load() != 1 {
				t.Fatalf("classified failure lost acknowledged manual report: outcome=%v calls=%d err=%v", outcome, calls.Load(), err)
			}
			var contactErr exchange.Error
			if errors.As(err, &contactErr) {
				t.Fatalf("verified manual reply became an unknown exchange: %v", err)
			}
		})
	}
}

func TestOwnerContinuationRequiresTaskMetadataSubjectBeforeDialAndHost(t *testing.T) {
	for _, kind := range []infrabinding.SavedBindingKind{infrabinding.SavedBindingTaskSubmission, infrabinding.SavedBindingTaskStop, infrabinding.SavedBindingWorkspaceRequest} {
		t.Run(string(kind), func(t *testing.T) {
			exerciseOwnerContinuationSubject(t, kind)
		})
	}
}

func exerciseOwnerContinuationSubject(t *testing.T, kind infrabinding.SavedBindingKind) {
	t.Helper()
	source, _ := bindingfixture.SavedBindingSourceFixture(t, kind)
	f := newOwnerContactFixture(t)
	source.RootID = f.auth.Request.RootID
	selected := infrastartup.InitialOperation{Kind: infrastartup.InitialPrepareContinuation, Source: source}
	if err := selected.Validate(source.RootID); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("non-metadata initial subject: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	_, err := infraclient.RequestBoundPreparation(ctx, f.reader, f.auth.Request.Owner, infrapreparation.PreparationRequest{Operation: selected})
	if !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("non-metadata bound subject: %v", err)
	}
	requireNoOwnerContactConnection(t, f.auth.Listener)
	var calls atomic.Int32
	server := newOwnerServerFixture(t, &ownerServerTestHost{continuation: func(context.Context, Operation, infralaunch.LaunchContext, infrabinding.SavedBindingSource, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, error) {
		calls.Add(1)
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}})
	request := server.request(t, ownerframe.OwnerPrepareContinuation)
	request.Source = source
	request.Source.RootID = request.RootID
	if err = request.Validate(); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("wire admitted non-metadata: %v", err)
	}
	server.start()
	connection := server.dial(t)
	// Raw encoding exercises the server's untrusted-frame validation too.
	frame, encodeErr := json.Marshal(request)
	if encodeErr != nil {
		t.Fatal(encodeErr)
	}
	if _, err = connection.Write(append(frame, '\n')); err != nil {
		t.Fatal(err)
	}
	if _, err = ownerframe.ReadOwnerFrame[ownerframe.OwnerReply](bufio.NewReader(connection)); !errors.Is(err, io.EOF) {
		t.Fatalf("invalid subject was not frame-refused: %v", err)
	}
	if calls.Load() != 0 || server.server.diagnostic() == nil {
		t.Fatalf("invalid source reached host or escaped diagnostics: calls=%d", calls.Load())
	}
}

func TestOwnerManualReportSurvivesLateBusyWithoutDisposition(t *testing.T) {
	report := infrapreparation.ManualMigrationReport{State: infrapreparation.ManualMigrationMigrated, Legacy: infrapreparation.ManualMigrationLegacyRecovered, Active: infrapreparation.ManualMigrationActiveNone}
	f := newOwnerServerFixture(t, &ownerServerTestHost{manual: func(context.Context, Operation, infralaunch.LaunchContext, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, error) {
		return infradisposition.Disposition{}, report, task.ErrLockBusy
	}})
	f.start()
	owner := f.request(t, ownerframe.OwnerStatus).Owner
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	outcome, err := infraclient.RequestBoundPreparation(ctx, contextPassiveReader(t, f.entry.journal), owner, infrapreparation.PreparationRequest{Operation: infrastartup.InitialOperation{Kind: infrastartup.InitialMigrateOwn}})
	if err != nil || outcome.Condition != infradisposition.PreparationFault || outcome.Report != report || outcome.Disposition != (infradisposition.Disposition{}) {
		t.Fatalf("late busy erased acknowledged manual report: outcome=%v err=%v", outcome, err)
	}
}

func TestOwnerManualSuccessRequiresReport(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{manual: func(context.Context, Operation, infralaunch.LaunchContext, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, error) {
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, infrapreparation.ManualMigrationReport{}, nil
	}})
	f.start()
	owner := f.request(t, ownerframe.OwnerStatus).Owner
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	outcome, err := infraclient.RequestBoundPreparation(ctx, contextPassiveReader(t, f.entry.journal), owner, infrapreparation.PreparationRequest{Operation: infrastartup.InitialOperation{Kind: infrastartup.InitialMigrateOwn}})
	if err != nil || outcome.Condition != infradisposition.PreparationFault || !outcome.Failure.IndependentFault {
		t.Fatalf("manual success omitted required report: outcome=%v err=%v", outcome, err)
	}
	reply := ownerframe.ReplyFor(f.request(t, ownerframe.OwnerMigrateOwn), ownerframe.OwnerOK)
	reply.Target = infraorigin.Record{Root: f.root, RootID: reply.RootID}
	reply.Startup = owner
	reply.Disposition = infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}
	if err = reply.Validate(); err == nil {
		t.Fatal("manual OK frame without report accepted")
	}
}

func TestWarmOwnerWireClassifiesOnlyCleanBusyAndIncompatible(t *testing.T) {
	for _, test := range []struct {
		name  string
		cause error
		code  ownerframe.OwnerReplyCode
	}{
		{"local-busy", task.ErrLockBusy, ownerframe.OwnerBusy},
		{"remote-busy", infraprotocol.ErrOwnerBusy, ownerframe.OwnerBusy},
		{"joined-busy", errors.Join(task.ErrLockBusy, infraprotocol.ErrOwnerBusy), ownerframe.OwnerBusy},
		{"local-incompatible", infraprotocol.ErrOwnerIncompatible, ownerframe.OwnerIncompatible},
		{"remote-incompatible", infraprotocol.ErrOwnerIncompatible, ownerframe.OwnerIncompatible},
		{"joined-incompatible", errors.Join(infraprotocol.ErrOwnerIncompatible, infraprotocol.ErrOwnerIncompatible), ownerframe.OwnerIncompatible},
		{"busy-with-storage-fault", errors.Join(task.ErrLockBusy, errors.New("storage read failed")), ownerframe.OwnerFault},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			f := newOwnerServerFixture(t, &ownerServerTestHost{ensure: func(context.Context, Operation, infralaunch.LaunchContext, infraobservation.DaemonStartGuard, DaemonWaitOwner) (infradisposition.Disposition, error) {
				calls.Add(1)
				return infradisposition.Disposition{}, test.cause
			}})
			f.start()
			connection := f.dial(t)
			if err := ownerframe.WriteOwnerFrame(connection, f.request(t, ownerframe.OwnerEnsureOwn)); err != nil {
				t.Fatal(err)
			}
			if reply := readServerReply(t, connection); reply.Code != test.code || reply.Disposition != (infradisposition.Disposition{}) || calls.Load() != 1 {
				t.Fatalf("wire classification lost cause: code=%s want=%s calls=%d disposition=%v", reply.Code, test.code, calls.Load(), reply.Disposition)
			}
		})
	}
}

func TestWarmOwnerWireRetainsCleanupBusyAsFault(t *testing.T) {
	var retained *retainedPreparationTestError
	f := newOwnerServerFixture(t, &ownerServerTestHost{ensure: func(context.Context, Operation, infralaunch.LaunchContext, infraobservation.DaemonStartGuard, DaemonWaitOwner) (infradisposition.Disposition, error) {
		return infradisposition.Disposition{}, retained
	}})
	retained = newRetainedPreparationTestError(t, f.root)
	retained.cause = task.ErrLockBusy
	f.expectedCleanupFault = retained
	f.start()
	connection := f.dial(t)
	if err := ownerframe.WriteOwnerFrame(connection, f.request(t, ownerframe.OwnerEnsureOwn)); err != nil {
		t.Fatal(err)
	}
	if reply := readServerReply(t, connection); reply.Code != ownerframe.OwnerFault {
		t.Fatalf("cleanup busy misclassified as clean retryable busy: %s", reply.Code)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	err := f.server.stopAcceptAndDrain(ctx)
	var actual *retainedPreparationTestError
	if !errors.As(err, &actual) || actual != retained || !f.server.isClosing() {
		t.Fatalf("wire failure lost actual retained cleanup graph: %v", err)
	}
	retained.assertLeaseHeld(t, ctx)
}

func TestWarmOwnerCleanBusyDoesNotMaskLaterFault(t *testing.T) {
	var calls atomic.Int32
	fault := errors.New("later preparation storage fault")
	f := newOwnerServerFixture(t, &ownerServerTestHost{ensure: func(context.Context, Operation, infralaunch.LaunchContext, infraobservation.DaemonStartGuard, DaemonWaitOwner) (infradisposition.Disposition, error) {
		if calls.Add(1) == 1 {
			return infradisposition.Disposition{}, errors.Join(task.ErrLockBusy, infraprotocol.ErrOwnerBusy)
		}
		return infradisposition.Disposition{}, fault
	}})
	f.start()
	for _, expected := range []ownerframe.OwnerReplyCode{ownerframe.OwnerBusy, ownerframe.OwnerFault} {
		connection := f.dial(t)
		if err := ownerframe.WriteOwnerFrame(connection, f.request(t, ownerframe.OwnerEnsureOwn)); err != nil {
			t.Fatal(err)
		}
		if reply := readServerReply(t, connection); reply.Code != expected {
			t.Fatalf("wrong preparation code: got=%s want=%s", reply.Code, expected)
		}
		if expected == ownerframe.OwnerBusy && f.server.diagnostic() != nil {
			t.Fatalf("clean busy consumed the first diagnostic slot: %v", f.server.diagnostic())
		}
	}
	if !errors.Is(f.server.diagnostic(), fault) || calls.Load() != 2 {
		t.Fatalf("later fault lost after clean busy: calls=%d diagnostic=%v", calls.Load(), f.server.diagnostic())
	}
}
