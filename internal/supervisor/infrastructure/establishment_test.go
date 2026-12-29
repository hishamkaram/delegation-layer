package infrastructure

import (
	"bufio"
	"context"
	"errors"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/authfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contextread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/exchangefixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/workslots"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestWarmOwnerOtherRootUnknownContactNeverFallsBack(t *testing.T) {
	b := newOwnerContactFixture(t)
	selected := warmOwnerContactRequestContext(t, b, runtime.GOOS)
	a := newOwnerServerFixture(t, &ownerServerTestHost{})
	work := warmOtherWork(t, a, b.auth.Intent, selected, b.auth.Intent.Inputs.Artifacts)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	before := producerBudgetTree(t, filepath.Join(b.journal.pin.Root(), "infrastructure"))
	var received atomic.Int32
	join := b.serve(t, func(_ *net.UnixConn, request ownerframe.OwnerRequest) error {
		received.Add(1)
		if request.Action != ownerframe.OwnerEnsureOwn || request.Context != work.request.Context {
			return infraorigin.ErrIdentity
		}
		return nil // Lost reply after receipt is an unknown outcome.
	})
	established, err := a.server.prepareOtherRoot(ctx, work)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := infraclient.RequestBoundPreparation(ctx, b.reader, established.Owner, infrapreparation.PreparationRequest{Context: work.request.Context})
	if err == nil || established.Owner != b.auth.Request.Owner {
		t.Fatalf("unknown owner contact became success/election: ref=%v disposition=%v err=%v", established.Owner, outcome.Disposition, err)
	}
	exchangefixture.RequireContactError(t, err)
	if joinErr := join(); joinErr != nil {
		t.Fatal(joinErr)
	}
	if received.Load() != 1 || !maps.Equal(before, producerBudgetTree(t, filepath.Join(b.journal.pin.Root(), "infrastructure"))) {
		t.Fatal("unknown contact replayed or changed durable startup evidence")
	}
	requireNoOwnerContactConnection(t, b.auth.Listener)
}

// A request selects native context independently of the immutable historical
// birth fixture. A foreign birth reference must never become a native request.
func warmOwnerContactRequestContext(t *testing.T, b ownerContactFixture, selectedOS string) infralaunch.LaunchContextReference {
	t.Helper()
	selected := contextForJournal(t, b.journal)
	selected.OS = selectedOS
	reference, _, err := b.journal.stageContext(t.Context(), selected)
	if err != nil {
		t.Fatal(err)
	}
	recorded, err := contextread.Passive(t.Context(), b.reader, reference)
	if err != nil {
		t.Fatal(err)
	}
	if recorded.OS != selectedOS {
		t.Fatalf("request context OS=%q want=%q", recorded.OS, selectedOS)
	}
	if err = reference.ValidateContext(recorded, b.journal.pin.Root(), b.journal.pin.RootID()); err != nil {
		t.Fatal(err)
	}
	return reference
}

func TestWarmOwnerOtherRootForeignSelectedContextNeverContacts(t *testing.T) {
	b := newOwnerContactFixture(t)
	foreignOS := "darwin"
	if runtime.GOOS == foreignOS {
		foreignOS = "linux"
	}
	if foreignOS == runtime.GOOS {
		t.Fatal("foreign request fixture selected the native OS")
	}
	selected := warmOwnerContactRequestContext(t, b, foreignOS)
	a := newOwnerServerFixture(t, &ownerServerTestHost{})
	work := warmOtherWork(t, a, b.auth.Intent, selected, b.auth.Intent.Inputs.Artifacts)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	before := producerBudgetTree(t, filepath.Join(b.journal.pin.Root(), "infrastructure"))
	established, err := a.server.prepareOtherRoot(ctx, work)
	if !errors.Is(err, infraorigin.ErrIdentity) || established != (infrapreparation.EstablishedOwner{}) {
		t.Fatalf("foreign selected context reached warm contact/election: owner=%v err=%v", established, err)
	}
	requireNoOwnerContactConnection(t, b.auth.Listener)
	if !maps.Equal(before, producerBudgetTree(t, filepath.Join(b.journal.pin.Root(), "infrastructure"))) {
		t.Fatal("foreign selected context changed B startup evidence")
	}
}

func warmOtherWork(t *testing.T, a *ownerServerFixture, intent infrastartup.StartupIntent, selected infralaunch.LaunchContextReference, artifacts infrastartup.Artifacts) acceptedOwnerWork {
	t.Helper()
	request := a.request(t, ownerframe.OwnerEnsureOther)
	request.Target = infraorigin.Record{Root: intent.Inputs.Root, RootID: intent.Inputs.RootID}
	request.Context = selected
	return acceptedOwnerWork{request: request, operation: a.entry.operation}
}

func TestWarmOwnerOtherRootNativeAuthenticationFailureNeverFallsBack(t *testing.T) {
	b := warmOwnerWrongUIDFixture(t)
	a := newOwnerServerFixture(t, &ownerServerTestHost{})
	work := warmOtherWork(t, a, b.auth.Intent, b.auth.Intent.Inputs.Context, b.auth.Intent.Inputs.Artifacts)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	before := producerBudgetTree(t, filepath.Join(b.journal.pin.Root(), "infrastructure"))
	join := warmOwnerNoRequestBytes(t, b.auth.Listener)
	established, err := a.server.prepareOtherRoot(ctx, work)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := infraclient.RequestBoundPreparation(ctx, b.reader, established.Owner, infrapreparation.PreparationRequest{Context: work.request.Context})
	if !errors.Is(err, infraorigin.ErrIdentity) || established.Owner != b.auth.Request.Owner {
		t.Fatalf("native authentication failure became success/election: ref=%v disposition=%v err=%v", established.Owner, outcome.Disposition, err)
	}
	exchangefixture.RequireContactError(t, err)
	join()
	if !maps.Equal(before, producerBudgetTree(t, filepath.Join(b.journal.pin.Root(), "infrastructure"))) {
		t.Fatal("native authentication failure changed startup evidence")
	}
	requireNoOwnerContactConnection(t, b.auth.Listener)
}

func warmOwnerWrongUIDFixture(t *testing.T) ownerContactFixture {
	t.Helper()
	auth := authfixture.New(t)
	if err := errors.Join(auth.Client.Close(), auth.Server.Close()); err != nil {
		t.Fatal(err)
	}
	journal, err := openIntentJournal(t.Context(), auth.Store, true)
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
		t.Fatalf("authentication fixture lease: %t %v", acquired, err)
	}
	selected := contextForJournal(t, journal)
	selected.OS = runtime.GOOS
	reference, _, err := journal.stageContext(t.Context(), selected)
	if err != nil {
		t.Fatal(err)
	}
	auth.Intent.Inputs.Context = reference
	auth.Assumption.UID++
	auth.Rebind(t)
	requireJournalPut(t, journal, lease, auth.Intent)
	// Shape-valid historical evidence must never defeat native peer UID checks.
	writeOwnerEvidenceFixture(t, journal, recordpath.AssumptionName(auth.Intent.Sequence), auth.Assumption)
	if _, err = journal.putPublication(t.Context(), lease, auth.Publication); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(auth.Publication.Endpoint.Path, 0o600); err != nil {
		t.Fatal(err)
	}
	return ownerContactFixture{auth: auth, journal: journal, lease: lease, reader: contextPassiveReader(t, journal)}
}

func warmOwnerNoRequestBytes(t *testing.T, listener *net.UnixListener) func() {
	t.Helper()
	done := make(chan error, 1)
	joined := false
	join := func() {
		if !joined {
			if err := <-done; err != nil {
				t.Error(err)
			}
			joined = true
		}
	}
	t.Cleanup(join)
	go func() {
		connection, err := listener.AcceptUnix()
		if err != nil {
			done <- err
			return
		}
		if err = connection.SetDeadline(time.Now().Add(hanglimit.Duration)); err != nil {
			done <- errors.Join(err, connection.Close())
			return
		}
		var data [1]byte
		n, readErr := connection.Read(data[:])
		if n != 0 {
			readErr = errors.New("unauthenticated peer received request bytes")
		} else if errors.Is(readErr, io.EOF) {
			readErr = nil
		}
		done <- errors.Join(readErr, connection.Close())
	}()
	return join
}

func TestWarmOwnerOtherRootUsesRequestContextWithoutNewBirth(t *testing.T) {
	var calls atomic.Int32
	var expected infralaunch.LaunchContext
	var expectedBirth infralaunch.LaunchContextReference
	var expectedDeadline time.Time
	b := newOwnerServerFixture(t, &ownerServerTestHost{ensure: func(ctx context.Context, op Operation, selected infralaunch.LaunchContext, _ infraobservation.DaemonStartGuard, _ DaemonWaitOwner) (infradisposition.Disposition, error) {
		calls.Add(1)
		if !slices.Equal(selected.ControlEnvironment, expected.ControlEnvironment) || selected.Root != expected.Root || selected.RootID != expected.RootID {
			t.Error("B did not receive C2 from this request")
		}
		if deadline, finite := ctx.Deadline(); !finite || !deadline.Equal(expectedDeadline) {
			t.Error("B contact replaced the authenticated deadline")
		}
		if op.Intent().Inputs.Context != expectedBirth {
			t.Error("B rewrote its immutable C1 birth selection")
		}
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}})
	expectedBirth = b.entry.operation.defaultContextReference()
	expected = b.birthContext(t)
	expected.ControlEnvironment = []string{"WARM_OWNER_CONTEXT=C2"}
	selected, _, err := b.entry.journal.stageContext(t.Context(), expected)
	if err != nil {
		t.Fatal(err)
	}
	before := producerBudgetTree(t, filepath.Join(b.root, "infrastructure"))
	b.start()
	a := newOwnerServerFixture(t, &ownerServerTestHost{})
	a.start()
	target, err := infraorigin.NewOrigin(b.root, expected.RootID)
	if err != nil {
		t.Fatal(err)
	}
	expectedDeadline = time.Now().Add(10 * time.Second)
	ctx, cancel := context.WithDeadline(t.Context(), expectedDeadline)
	defer cancel()
	// The real public client validates A's complete wire reply, including the
	// nonzero exact B startup, through peerauth.Reply.
	established, err := infraclient.RequestOtherEstablishment(ctx, contextPassiveReader(t, a.entry.journal), a.request(t, ownerframe.OwnerStatus).Owner, target, selected, infrastartup.InitialOperation{})
	if err != nil {
		t.Fatal(err)
	}
	assertEstablishedOnly(t, established, b.request(t, ownerframe.OwnerStatus).Owner, calls.Load())
	outcome, err := infraclient.RequestBoundPreparation(ctx, contextPassiveReader(t, b.entry.journal), established.Owner, infrapreparation.PreparationRequest{Context: selected})
	reference, disposition := outcome.Startup, outcome.Disposition
	if err != nil || reference != b.request(t, ownerframe.OwnerStatus).Owner || disposition.Kind != infradisposition.DispositionWarmReuse || calls.Load() != 1 {
		t.Fatalf("warm B did not prepare C2: calls=%d reference=%v disposition=%v err=%v", calls.Load(), reference, disposition, err)
	}
	if !maps.Equal(before, producerBudgetTree(t, filepath.Join(b.root, "infrastructure"))) {
		t.Fatal("warm contact changed B's stored birth/context evidence or created another startup")
	}
}

func TestWarmOwnerOtherRootPendingContextsPreserveBirth(t *testing.T) {
	for _, assumed := range []bool{false, true} {
		t.Run(map[bool]string{false: "pending", true: "assumed-unpublished"}[assumed], func(t *testing.T) {
			exerciseWarmOwnerPendingContextReplies(t, assumed)
		})
	}
}

func exerciseWarmOwnerPendingContextReplies(t *testing.T, assumed bool) {
	t.Helper()
	b := producerFixture(t)
	intent := seedProducerIntent(t, b, 1, false)
	if assumed {
		assumption, _ := evidenceForIntent(t, intent)
		if created, err := b.journal.putAssumption(t.Context(), b.lease, assumption); err != nil || !created {
			t.Fatalf("unpublished B assumption: %t %v", created, err)
		}
	}
	selected := b.request.Context.Clone()
	selected.ControlEnvironment = []string{"WARM_OWNER_CONTEXT=C2"}
	c2, _, err := b.journal.stageContext(t.Context(), selected)
	if err != nil {
		t.Fatal(err)
	}
	before := producerBudgetTree(t, filepath.Join(b.journal.pin.Root(), "infrastructure"))
	a := newOwnerServerFixture(t, &ownerServerTestHost{})
	writes := make(chan ownerframe.OwnerReply, 2)
	a.server.writeReply = func(connection *net.UnixConn, reply ownerframe.OwnerReply) error {
		a.server.mu.Lock()
		admitted := a.server.connectionCount(workslots.Operation)
		a.server.mu.Unlock()
		if admitted != 1 {
			t.Errorf("A released capacity before completing B observation: %d", admitted)
		}
		writes <- reply
		return ownerframe.WriteOwnerFrame(connection, reply)
	}
	a.start()
	for _, test := range []struct {
		selected infralaunch.LaunchContextReference
		code     ownerframe.OwnerReplyCode
		contact  time.Duration
	}{
		{intent.Inputs.Context, ownerframe.OwnerTimeout, time.Second},
		// A different context must return busy without waiting for B's original
		// startup deadline. It has no 150ms handshake latency requirement.
		{c2, ownerframe.OwnerBusy, 5 * time.Second},
	} {
		request := a.request(t, ownerframe.OwnerEnsureOther)
		request.Target = infraorigin.Record{Root: intent.Inputs.Root, RootID: intent.Inputs.RootID}
		request.Context = test.selected
		request.Deadline = time.Now().Add(test.contact).UTC().Format(time.RFC3339Nano)
		assertWarmPendingContextReply(t, a, request, test.code, writes)
	}
	if !maps.Equal(before, producerBudgetTree(t, filepath.Join(b.journal.pin.Root(), "infrastructure"))) {
		t.Fatal("pending context requests renewed B's deadline or changed its startup/context evidence")
	}
}

func assertEstablishedOnly(t *testing.T, established infrapreparation.EstablishedOwner, expected infrastartup.StartupReference, calls int32) {
	t.Helper()
	if established.Owner != expected || established.InitialResultFor != (infrastartup.StartupReference{}) || calls != 0 {
		t.Fatalf("A did not return established-only B: owner=%v calls=%d", established, calls)
	}
}

func assertWarmPendingContextReply(t *testing.T, a *ownerServerFixture, request ownerframe.OwnerRequest, expected ownerframe.OwnerReplyCode, writes <-chan ownerframe.OwnerReply) {
	t.Helper()

	connection := a.dial(t)
	if err := ownerframe.WriteOwnerFrame(connection, request); err != nil {
		t.Fatal(err)
	}
	reply, readErr := ownerframe.ReadOwnerFrame[ownerframe.OwnerReply](bufio.NewReader(connection))
	if expected == ownerframe.OwnerTimeout {
		if readErr != nil && !errors.Is(readErr, io.EOF) || readErr == nil && reply.Code != ownerframe.OwnerTimeout {
			t.Fatalf("pending context did not wait for original deadline: %s", reply.Code)
		}
	} else if readErr != nil || reply.Code != expected || reply.Disposition != (infradisposition.Disposition{}) {
		t.Fatalf("pending context reply=%s want=%s disposition=%v eof=%t expired=%t err=%v", reply.Code, expected, reply.Disposition, errors.Is(readErr, io.EOF), errors.Is(readErr, context.DeadlineExceeded), readErr)
	}
	select {
	case written := <-writes:
		if written.Code != expected {
			t.Fatalf("A did not retain same-attempt wait until deadline: %s want %s", written.Code, expected)
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("A did not finish bounded observation")
	}
}
