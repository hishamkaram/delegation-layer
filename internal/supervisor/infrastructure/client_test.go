package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/exchangefixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerwire"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/wirefixture"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestOwnerClientRejectsLivePreviousCodecWithoutRewritingRecords(t *testing.T) {
	f := newOwnerContactFixture(t)
	if f.auth.Publication.Protocol != 3 || ownerwire.Protocol != 4 || ownerwire.StopProtocol != 1 {
		t.Fatal("owner wire, record and stop protocols were conflated")
	}
	join := f.serve(t, func(connection *net.UnixConn, request ownerframe.OwnerRequest) error {
		reply := ownerframe.ReplyFor(request, ownerframe.OwnerOK)
		reply.Protocol = 3
		data, err := json.Marshal(reply)
		if err != nil {
			return err
		}
		previous := strings.TrimSuffix(string(data), "}") + `,"migration":{"root_id":"","record_sha256":"","history_index":0}}` + "\n"
		_, err = connection.Write([]byte(previous))
		return err
	})
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	owner, err := infraclient.ProbeOwner(ctx, f.reader)
	if !errors.Is(err, infraprotocol.ErrOwnerIncompatible) || owner != (infrastartup.StartupReference{}) {
		t.Fatalf("live previous-codec owner was accepted: %v", err)
	}
	if err := join(); err != nil {
		t.Fatal(err)
	}
}

func TestOwnerClientPreservesManualReportAlongsidePreparationFault(t *testing.T) {
	for _, code := range []ownerframe.OwnerReplyCode{ownerframe.OwnerOK, ownerframe.OwnerFault, ownerframe.OwnerTimeout} {
		t.Run(string(code), func(t *testing.T) {
			f := newOwnerContactFixture(t)
			ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
			defer cancel()
			selected := infralaunch.LaunchContextReference{SHA256: wirefixture.OwnerWireDigest}
			report := infrapreparation.ManualMigrationReport{State: infrapreparation.ManualMigrationMigrated, Legacy: infrapreparation.ManualMigrationLegacyRecovered, Active: infrapreparation.ManualMigrationActiveNone}
			join := f.serve(t, func(connection *net.UnixConn, request ownerframe.OwnerRequest) error {
				reply := ownerframe.ReplyFor(request, code)
				reply.Disposition = infradisposition.Disposition{Kind: infradisposition.DispositionStarted, Context: selected}
				reply.Report = report
				reply.Target = infraorigin.Record{Root: f.journal.pin.Root(), RootID: request.RootID}
				reply.Startup = request.Owner
				return ownerframe.WriteOwnerFrame(connection, reply)
			})
			outcome, err := infraclient.RequestBoundPreparation(ctx, f.reader, f.auth.Request.Owner, infrapreparation.PreparationRequest{Operation: infrastartup.InitialOperation{Kind: infrastartup.InitialMigrateOwn}, Context: selected})
			if outcome.Report != report || outcome.Disposition != (infradisposition.Disposition{Kind: infradisposition.DispositionStarted, Context: selected}) || outcome.Condition != infradisposition.PreparationCondition(code) || err != nil {
				t.Fatalf("manual outcome changed: outcome=%v err=%v", outcome, err)
			}
			if joinErr := join(); joinErr != nil {
				t.Fatal(joinErr)
			}
		})
	}
}

func TestOwnerClientProbesAuthenticatedResidentAfterStartupDeadline(t *testing.T) {
	f := newOwnerContactFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	join := f.serve(t, func(connection *net.UnixConn, request ownerframe.OwnerRequest) error {
		if request.Action != ownerframe.OwnerStatus || request.Owner != f.auth.Request.Owner {
			return infraorigin.ErrIdentity
		}
		return ownerframe.WriteOwnerFrame(connection, ownerframe.ReplyFor(request, ownerframe.OwnerOK))
	})
	reference, err := infraclient.ProbeOwner(ctx, f.reader)
	if err != nil || reference != f.auth.Request.Owner {
		t.Fatalf("authenticated current owner: reference=%v err=%v", reference, err)
	}
	if err = join(); err != nil {
		t.Fatal(err)
	}
}

func TestOwnerClientProbePreservesReferenceAndReplyCause(t *testing.T) {
	for _, row := range []struct {
		code  ownerframe.OwnerReplyCode
		cause error
	}{
		{ownerframe.OwnerPending, infraprotocol.ErrOwnerPending},
		{ownerframe.OwnerBusy, infraprotocol.ErrOwnerBusy},
		{ownerframe.OwnerIncompatible, infraprotocol.ErrOwnerIncompatible},
		{ownerframe.OwnerFault, infraprotocol.ErrOwnerRequest},
		{ownerframe.OwnerTimeout, context.DeadlineExceeded},
	} {
		t.Run(string(row.code), func(t *testing.T) {
			f := newOwnerContactFixture(t)
			join := f.serve(t, func(connection *net.UnixConn, request ownerframe.OwnerRequest) error {
				return ownerframe.WriteOwnerFrame(connection, ownerframe.ReplyFor(request, row.code))
			})
			ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
			defer cancel()
			reference, err := infraclient.ProbeOwner(ctx, f.reader)
			if reference != f.auth.Request.Owner || !errors.Is(err, row.cause) {
				t.Fatalf("probe lost reference or reply cause: reference=%v err=%v", reference, err)
			}
			if row.code == ownerframe.OwnerTimeout && !errors.Is(err, infraprotocol.ErrOwnerRequest) {
				t.Fatal("owner timeout lost request-failure cause")
			}
			if err = join(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestOwnerClientOwnPreparationPreservesSelectedContext(t *testing.T) {
	f := newOwnerContactFixture(t)
	selected := contextForJournal(t, f.journal)
	selected.ControlEnvironment = append(selected.ControlEnvironment, "OWNER_CLIENT_SELECTED=one")
	reference, err := StageLaunchContext(t.Context(), f.auth.Store, selected)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	join := f.serve(t, func(connection *net.UnixConn, request ownerframe.OwnerRequest) error {
		if request.Context != reference || request.Action != ownerframe.OwnerEnsureOwn {
			return infraorigin.ErrIdentity
		}
		reply := ownerframe.ReplyFor(request, ownerframe.OwnerOK)
		reply.Target = infraorigin.Record{Root: f.journal.pin.Root(), RootID: f.journal.pin.RootID()}
		reply.Startup = request.Owner
		reply.Disposition = infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}
		return ownerframe.WriteOwnerFrame(connection, reply)
	})
	outcome, err := infraclient.RequestBoundPreparation(ctx, f.reader, f.auth.Request.Owner, infrapreparation.PreparationRequest{Context: reference})
	disposition := outcome.Disposition
	if err != nil || outcome.Condition != infradisposition.PreparationOK || disposition != (infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}) {
		t.Fatalf("own preparation: disposition=%v err=%v", disposition, err)
	}
	if err = join(); err != nil {
		t.Fatal(err)
	}
}

func TestOwnerClientDoesNotReplayBusyOrUnknownContact(t *testing.T) {
	for _, test := range []struct {
		name    string
		unknown bool
	}{{"busy", false}, {"unknown", true}} {
		t.Run(test.name, func(t *testing.T) { exerciseOwnerClientContactOutcome(t, test.unknown) })
	}
}

func exerciseOwnerClientContactOutcome(t *testing.T, unknown bool) {
	t.Helper()
	f := newOwnerContactFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	var received atomic.Int32
	join := f.serve(t, func(connection *net.UnixConn, request ownerframe.OwnerRequest) error {
		received.Add(1)
		if unknown {
			return nil
		}
		return ownerframe.WriteOwnerFrame(connection, ownerframe.ReplyFor(request, ownerframe.OwnerBusy))
	})
	outcome, err := infraclient.RequestBoundPreparation(ctx, f.reader, f.auth.Request.Owner, infrapreparation.PreparationRequest{})
	if unknown {
		if outcome != (infrapreparation.PreparationOutcome{}) || err == nil {
			t.Fatalf("unknown contact became success: outcome=%v err=%v", outcome, err)
		}
		exchangefixture.RequireContactError(t, err)
	} else if err != nil || outcome.Condition != infradisposition.PreparationBusy || outcome.Disposition != (infradisposition.Disposition{}) {
		t.Fatalf("verified busy outcome lost: outcome=%v err=%v", outcome, err)
	}
	if err = join(); err != nil {
		t.Fatal(err)
	}
	if received.Load() != 1 {
		t.Fatalf("received %d requests", received.Load())
	}
	requireNoOwnerContactConnection(t, f.auth.Listener)
}

func TestOwnerClientRequiresFiniteContextBeforeContact(t *testing.T) {
	f := newOwnerContactFixture(t)
	for _, ctx := range []context.Context{nil, context.Background()} {
		if _, err := infraclient.ProbeOwner(ctx, f.reader); !errors.Is(err, os.ErrInvalid) {
			t.Fatalf("unbounded probe: %v", err)
		}
	}
	requireNoOwnerContactConnection(t, f.auth.Listener)
}

// This is transport composition only. Source ownership and recovery eligibility
// remain the receiving resident's canonical read, never these fixture locators.

func TestOwnerClientPreservesSavedSubject(t *testing.T) {
	t.Helper()
	f := newOwnerContactFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	expected := wirefixture.PreparationSubject(ownerframe.OwnerRecoverSaved)
	expected.Source.RootID = f.journal.pin.RootID()
	join := f.serve(t, func(connection *net.UnixConn, request ownerframe.OwnerRequest) error {
		if request.Action != expected.Action || request.Source != expected.Source || request.Context != expected.Context {
			return infraorigin.ErrIdentity
		}
		return ownerframe.WriteOwnerFrame(connection, ownerframe.ReplyFor(request, ownerframe.OwnerIncompatible))
	})
	outcome, err := infraclient.RequestBoundPreparation(ctx, f.reader, f.auth.Request.Owner, infrapreparation.PreparationRequest{Operation: expected.PreparationOperation(), Context: expected.Context})
	if outcome.Disposition != (infradisposition.Disposition{}) || outcome.Condition != infradisposition.PreparationIncompatible || err != nil {
		t.Fatalf("subject contact outcome changed: outcome=%v err=%v", outcome, err)
	}
	if err = join(); err != nil {
		t.Fatal(err)
	}
}

func TestOwnerClientPreservesOtherRootSelectionWithoutBirth(t *testing.T) {
	f := newOwnerContactFixture(t)
	targetJournal, _ := journalFixture(t)
	target, err := infraorigin.NewOrigin(targetJournal.pin.Root(), targetJournal.pin.RootID())
	if err != nil {
		t.Fatal(err)
	}
	selected, err := StageLaunchContext(t.Context(), targetJournal.store, contextForJournal(t, targetJournal))
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	join := f.serve(t, func(connection *net.UnixConn, request ownerframe.OwnerRequest) error {
		if request.Action != ownerframe.OwnerEnsureOther || request.Target != (infraorigin.Record{Root: target.Root(), RootID: target.RootID()}) || request.Context != selected {
			return infraorigin.ErrIdentity
		}
		return ownerframe.WriteOwnerFrame(connection, ownerframe.ReplyFor(request, ownerframe.OwnerBusy))
	})
	established, err := infraclient.RequestOtherEstablishment(ctx, f.reader, f.auth.Request.Owner, target, selected, infrastartup.InitialOperation{})
	if established != (infrapreparation.EstablishedOwner{}) || !errors.Is(err, infraprotocol.ErrOwnerBusy) {
		t.Fatalf("other-root contact: owner=%v err=%v", established, err)
	}
	if err = join(); err != nil {
		t.Fatal(err)
	}
	if _, found, readErr := targetJournal.latestIntent(t.Context()); found || readErr != nil {
		t.Fatalf("request client created target startup: found=%t err=%v", found, readErr)
	}
}

func TestWarmOwnerBoundContactRejectsReplacementBeforeOwnerRecords(t *testing.T) {
	for _, published := range []bool{false, true} {
		t.Run(map[bool]string{false: "unpublished-S2", true: "published-S2"}[published], func(t *testing.T) {
			f := producerFixture(t)
			old := seedProducerIntent(t, f, 1, false)
			seedWarmOwnerEvidence(t, f, old, true)
			expected := startupfixture.SettlementReference(t, old)
			if _, _, err := f.journal.settleStartup(t.Context(), f.lease, expected); err != nil {
				t.Fatal(err)
			}
			current := seedProducerIntent(t, f, 2, false)
			if published {
				seedWarmOwnerEvidence(t, f, current, false)
			}
			reader := contextPassiveReader(t, f.journal)
			before := producerBudgetTree(t, f.journal.pin.Root())
			ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
			defer cancel()
			outcome, err := infraclient.RequestBoundPreparation(ctx, reader, expected, infrapreparation.PreparationRequest{Context: current.Inputs.Context})
			if !errors.Is(err, task.ErrLockBusy) || task.RecordAbsent(err) || outcome != (infrapreparation.PreparationOutcome{}) {
				t.Fatalf("bound contact selected replacement owner records: outcome=%v err=%v", outcome, err)
			}
			if !maps.Equal(before, producerBudgetTree(t, f.journal.pin.Root())) {
				t.Fatal("bound refusal mutated replaced owner state")
			}
		})
	}
}

func TestWarmOwnerBoundContactRejectsStaleReferenceBeforeDial(t *testing.T) {
	f := newOwnerContactFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	stale := f.auth.Request.Owner
	stale.Sequence++
	for _, expected := range []infrastartup.StartupReference{stale, {}} {
		outcome, err := infraclient.RequestBoundPreparation(ctx, f.reader, expected, infrapreparation.PreparationRequest{Context: f.auth.Intent.Inputs.Context})
		want := task.ErrLockBusy
		if expected == (infrastartup.StartupReference{}) {
			want = infraorigin.ErrIdentity
		}
		if !errors.Is(err, want) || outcome != (infrapreparation.PreparationOutcome{}) {
			t.Fatalf("stale/zero bound contact was sent: outcome=%v err=%v", outcome, err)
		}
		requireNoOwnerContactConnection(t, f.auth.Listener)
	}
}

func TestWarmOwnerRetainedAttemptTypedCauseNeverContacts(t *testing.T) {
	f := newOwnerContactFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	// This isolated cleanup fault has no native child. Production-store reader
	// closure is completed by finishProducerFailure; its sticky error retains the
	// attempt result and must prevent the consumer from following the typed cause.
	partial := &StartupAttempt{reader: contextPassiveReader(t, f.journal), closeErr: task.ErrLockBusy}
	retained, err := finishProducerFailure(partial, &OwnerContactRequiredError{Startup: f.auth.Request.Owner})
	if retained != partial || !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("fixture lost retained producer result: %v", err)
	}
	established, resultErr := prepareEstablishedRoot(ctx, retained, err)
	if !errors.Is(resultErr, err) || established != (infrapreparation.EstablishedOwner{}) {
		t.Fatalf("retained partial attempt followed contact cause: owner=%v err=%v", established, resultErr)
	}
	requireNoOwnerContactConnection(t, f.auth.Listener)
}

func TestWarmOwnerJoinedPostObservationRefusesReplacedStartup(t *testing.T) {
	f := newProducerNativeFixture(t)
	attempt, err := producerInvocation(t).establishOutside(t.Context(), f.store, f.request, f.host, f.native(t, nil))
	if attempt != nil {
		f.attempts = append(f.attempts, attempt)
	}
	if err != nil || attempt == nil {
		t.Fatalf("native S1 establishment: %v", err)
	}
	f.ready(t, attempt)
	// This passive observer holds no native Wait or instance ownership.
	joined := &StartupAttempt{target: f.store, pin: attempt.pin, intent: attempt.intent}
	f.attempts = append(f.attempts, joined)
	joined.reader, err = taskdir.OpenReadOnlyStoreContext(t.Context(), f.store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if ready, observeErr := joined.Observe(ctx); observeErr != nil || !ready || joined.NativeCompletion() != nil {
		t.Fatalf("joined native S1 observation: ready=%t err=%v", ready, observeErr)
	}
	expected := joined.Reference()
	closeWarmOwnerNativeChild(t, f, attempt)
	successor := warmOwnerSuccessorJournal(t, f)
	if _, _, err = successor.journal.settleStartup(t.Context(), successor.lease, expected); err != nil {
		t.Fatal(err)
	}
	current := seedProducerIntent(t, successor, 2, false)
	// S2 has not assumed or published. A real listener at its future endpoint
	// must see no contact; the refusal cannot depend on missing owner records.
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: infrastartup.OwnerEndpointPath(f.store.Root, current.Sequence), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := listener.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	// This is a fresh caller after native closure and successor setup. Keep its
	// contact budget independent of the earlier passive observation's deadline.
	contact, cancelContact := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancelContact()
	outcome, err := infraclient.RequestBoundPreparation(contact, joined.reader, expected, infrapreparation.PreparationRequest{Context: current.Inputs.Context})
	if !errors.Is(err, task.ErrLockBusy) || task.RecordAbsent(err) || outcome != (infrapreparation.PreparationOutcome{}) {
		t.Fatalf("post-observation contact selected S2: outcome=%v err=%v", outcome, err)
	}
	requireNoOwnerContactConnection(t, listener)
}

func closeWarmOwnerNativeChild(t *testing.T, f *producerNativeFixture, attempt *StartupAttempt) {
	t.Helper()
	if err := f.stop.Close(); err != nil {
		t.Fatal(err)
	}
	f.stop = nil
	select {
	case <-attempt.NativeCompletion():
		if waitErr, complete := attempt.NativeWaitError(); !complete || waitErr != nil {
			t.Fatalf("native S1 Wait incomplete or failed: %v", waitErr)
		}
	case <-time.After(hanglimit.Duration):
		f.retain = true
		t.Fatal("native S1 did not close after its cooperative release")
	}
}

func warmOwnerSuccessorJournal(t *testing.T, f *producerNativeFixture) producerDataFixture {
	t.Helper()
	journal, err := openIntentJournal(t.Context(), f.store, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := journal.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	lease, acquired, err := journal.tryAcquire(t.Context())
	if lease != nil {
		t.Cleanup(func() {
			if closeErr := lease.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		})
	}
	if err != nil || !acquired {
		t.Fatalf("native S1 closed but successor lease unavailable: %t %v", acquired, err)
	}
	return producerDataFixture{journal: journal, lease: lease, request: f.request, host: f.host}
}
