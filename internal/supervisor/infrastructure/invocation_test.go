package infrastructure

import (
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	processplacement "github.com/hishamkaram/delegation-layer/internal/lifetime/placement"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func unsetInvocationOrigin(t *testing.T) {
	t.Helper()
	previous, present := os.LookupEnv(infraorigin.OriginEnvironment)
	t.Cleanup(func() {
		var err error
		if present {
			err = os.Setenv(infraorigin.OriginEnvironment, previous)
		} else {
			err = os.Unsetenv(infraorigin.OriginEnvironment)
		}
		if err != nil {
			t.Error("restore invocation origin environment")
		}
	})
	if err := os.Unsetenv(infraorigin.OriginEnvironment); err != nil {
		t.Fatal("unset invocation origin environment")
	}
}

func setInvocationOrigin(t *testing.T, origin infraorigin.Origin) {
	t.Helper()
	environment, err := infraorigin.WithOrigin(nil, origin)
	if err != nil {
		t.Fatal(err)
	}
	_, value, found := strings.Cut(environment[0], "=")
	if !found {
		t.Fatal("encoded origin lacks environment value")
	}
	t.Setenv(infraorigin.OriginEnvironment, value)
}

func TestInvocationSourceCaptureContextPrecedesEnvironment(t *testing.T) {
	t.Setenv(infraorigin.OriginEnvironment, "malformed invocation locator")
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		want error
	}{
		{name: "nil", want: os.ErrInvalid},
		{name: "canceled", ctx: canceled, want: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, err := CaptureInvocationSource(tc.ctx)
			_, found := source.Origin()
			if !errors.Is(err, tc.want) || found || source.outside.environment != nil {
				t.Fatalf("invalid context captured invocation: found=%t err=%v", found, err)
			}
		})
	}
}

func TestInvocationSourceOriginIsImmutableRoutingOnly(t *testing.T) {
	f := producerFixture(t)
	origin, err := infraorigin.NewOrigin(filepath.Join(f.journal.pin.Root(), "unopened-origin"), f.journal.pin.RootID())
	if err != nil {
		t.Fatal(err)
	}
	setInvocationOrigin(t, origin)
	// Positive containment is compatible with routing data, never outside birth.
	t.Setenv("DELEGATION_LAYER_PROCESS_SCOPE", "pg:"+strings.Repeat("a", 32))
	before := producerBudgetTree(t, f.journal.pin.Root())
	source, err := CaptureInvocationSource(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(infraorigin.OriginEnvironment, "later selected environment")
	observed, found := source.Origin()
	if !found || observed != origin {
		t.Fatal("source did not retain the original locator")
	}
	// Origin is a value copy; changing the returned value cannot change the source.
	observed = infraorigin.Origin{}
	if retained, ok := source.Origin(); !ok || retained != origin || observed == retained {
		t.Fatal("returned origin aliases source state")
	}
	attempt, err := source.EstablishOutside(t.Context(), f.journal.store, f.request, f.host)
	ownProducerAttempt(t, attempt)
	if !errors.Is(err, infraorigin.ErrIdentity) || attempt != nil || f.host.calls != 0 {
		t.Fatalf("origin minted outside authority: prepare=%d err=%v", f.host.calls, err)
	}
	if !maps.Equal(before, producerBudgetTree(t, f.journal.pin.Root())) {
		t.Fatal("routing capture/refusal changed target state or opened origin")
	}
}

func TestInvocationSourceMalformedOriginIsRedacted(t *testing.T) {
	const privateValue = "invocation-private-value"
	for _, raw := range []string{
		privateValue,
		`{"root":"/", "root_id":"invalid", "` + privateValue + `":"value"}`,
	} {
		t.Run("invalid locator", func(t *testing.T) {
			t.Setenv(infraorigin.OriginEnvironment, raw)
			source, err := CaptureInvocationSource(t.Context())
			_, found := source.Origin()
			if !errors.Is(err, infraorigin.ErrIdentity) || found || source.outside.environment != nil {
				t.Fatalf("malformed locator captured a source: found=%t err=%v", found, err)
			}
			if strings.Contains(err.Error(), privateValue) || err.Error() != "infrastructure identity mismatch: invalid invocation origin" {
				t.Fatal("malformed locator exposed environment content")
			}
		})
	}
}

func TestInvocationSourceActualScopeWithoutOriginRefusesCapture(t *testing.T) {
	unsetInvocationOrigin(t)
	t.Setenv("DELEGATION_LAYER_PROCESS_SCOPE", "pg:"+strings.Repeat("a", 32))
	source, err := CaptureInvocationSource(t.Context())
	_, found := source.Origin()
	if !errors.Is(err, processplacement.ErrTaskContained) || found || source.outside.environment != nil {
		t.Fatalf("actual task marker minted outside capture: found=%t err=%v", found, err)
	}
}

func TestInvocationSourceInvalidEstablishmentLeavesTargetUntouched(t *testing.T) {
	f := producerFixture(t)
	unsetInvocationOrigin(t)
	source, err := CaptureInvocationSource(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	before := producerBudgetTree(t, f.journal.pin.Root())
	for _, tc := range []struct {
		name   string
		source InvocationSource
		ctx    context.Context
		target *taskdir.Store
		host   EstablishmentHost
		want   error
	}{
		{name: "zero", ctx: t.Context(), target: f.journal.store, host: f.host, want: os.ErrInvalid},
		{name: "nil context", source: source, target: f.journal.store, host: f.host, want: os.ErrInvalid},
		{name: "canceled", source: source, ctx: canceled, target: f.journal.store, host: f.host, want: context.Canceled},
		{name: "nil target", source: source, ctx: t.Context(), host: f.host, want: os.ErrInvalid},
		{name: "nil host", source: source, ctx: t.Context(), target: f.journal.store, want: os.ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempt, err := tc.source.EstablishOutside(tc.ctx, tc.target, f.request, tc.host)
			ownProducerAttempt(t, attempt)
			if !errors.Is(err, tc.want) || attempt != nil || f.host.calls != 0 {
				t.Fatalf("invalid source reached establishment: prepare=%d err=%v", f.host.calls, err)
			}
		})
	}
	if !maps.Equal(before, producerBudgetTree(t, f.journal.pin.Root())) {
		t.Fatal("invalid invocation source changed target state")
	}
	if _, found := (InvocationSource{}).Origin(); found {
		t.Fatal("zero source invented an origin")
	}
}

func TestInvocationSourceEmptyEnvironmentRemainsValidCapturedState(t *testing.T) {
	requireComponentEntryTestHost(t)
	for _, environment := range [][]string{nil, {}} {
		f := producerFixture(t)
		releaseProducerFixtureLease(t, f)
		outside, err := captureOutsideProducer(t.Context(), environment)
		if err != nil {
			t.Fatal(err)
		}
		if outside.environment == nil || len(outside.environment) != 0 {
			t.Fatal("successful empty capture lost its valid state")
		}
		refusal := errors.New("fixture refuses native Start")
		starts := 0
		source := InvocationSource{outside: outside}
		attempt, err := source.establishOutside(t.Context(), f.journal.store, f.request, f.host, producerNative{
			start: func(command *exec.Cmd) error {
				starts++
				if command.Env == nil || len(command.Env) != 0 {
					t.Error("empty capture inherited the ambient environment")
				}
				return refusal
			},
		})
		ownProducerAttempt(t, attempt)
		if !errors.Is(err, refusal) || attempt == nil || attempt.Reference().Sequence != 1 || starts != 1 || f.host.calls != 1 {
			t.Fatalf("empty capture refused establishment: starts=%d prepare=%d err=%v", starts, f.host.calls, err)
		}
	}
}

// This component uses the existing fixed-argv test-image adapter only at
// Start/Wait. Public capture still observes actual environment/native placement.
func TestInvocationSourceNativeBirthRetainsEntrySnapshotAndSingleOwner(t *testing.T) {
	unsetInvocationOrigin(t)
	t.Setenv("INVOCATION_SOURCE_FIXTURE", "captured")
	f := newProducerNativeFixture(t)
	source, err := CaptureInvocationSource(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, found := source.Origin(); found {
		t.Fatal("outside capture invented origin routing")
	}
	t.Setenv("INVOCATION_SOURCE_FIXTURE", "rebased")
	t.Setenv(infraorigin.OriginEnvironment, "selected launch context")
	t.Setenv("DELEGATION_LAYER_PROCESS_SCOPE", "pg:"+strings.Repeat("a", 32))
	attempt, err := source.establishOutside(t.Context(), f.store, f.request, f.host, f.native(t, nil))
	if attempt != nil {
		f.attempts = append(f.attempts, attempt)
	}
	if err != nil || attempt == nil || attempt.Reference().Sequence != 1 || attempt.NativeCompletion() == nil {
		t.Fatalf("captured outside birth lost acceptance/Wait: %v", err)
	}
	f.ready(t, attempt)
	if !slices.Equal(f.command.Env, f.raw) || !slices.Contains(f.command.Env, "INVOCATION_SOURCE_FIXTURE=captured") {
		t.Fatal("native birth used later environment or selected launch overlay")
	}
	assertInvocationSourceLiveJoin(t, f, source, attempt)
}

func assertInvocationSourceLiveJoin(t *testing.T, f *producerNativeFixture, source InvocationSource, attempt *StartupAttempt) {
	t.Helper()
	if err := attempt.Close(); err != nil {
		t.Fatal(err)
	}
	joined, joinErr := source.EstablishOutside(t.Context(), f.store, f.request, f.host)
	if joined != nil {
		f.attempts = append(f.attempts, joined)
	}
	var contact *OwnerContactRequiredError
	if !errors.As(joinErr, &contact) || joined != nil || contact.Startup != attempt.Reference() || f.host.calls != 1 {
		t.Fatalf("same source failed to join sole resident: prepare=%d err=%v", f.host.calls, joinErr)
	}
	select {
	case <-attempt.NativeCompletion():
		t.Fatal("closing source attempt stopped the resident")
	default:
	}
}

func TestInvocationSourceUsesCanonicalTargetPin(t *testing.T) {
	unsetInvocationOrigin(t)
	f := producerFixture(t)
	releaseProducerFixtureLease(t, f)
	source, err := CaptureInvocationSource(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	originalID := f.journal.store.RootID
	f.host.prepare = func(context.Context, *taskdir.Store) error {
		f.journal.store.RootID = "replaced-target"
		return nil
	}
	t.Cleanup(func() { f.journal.store.RootID = originalID })
	attempt, err := source.EstablishOutside(t.Context(), f.journal.store, f.request, f.host)
	ownProducerAttempt(t, attempt)
	f.journal.store.RootID = originalID
	if err == nil || attempt != nil || f.host.calls != 1 {
		t.Fatalf("target changed during preparation reached birth: prepare=%d err=%v", f.host.calls, err)
	}
	if _, readErr := f.journal.readIntent(t.Context(), 1); !task.RecordAbsent(readErr) {
		t.Fatalf("target pin failure admitted startup or lost readback: %v", readErr)
	}
}

func TestInvocationSourceStartFailureRetainsAcceptanceAndBorrowedStore(t *testing.T) {
	unsetInvocationOrigin(t)
	f := producerFixture(t)
	releaseProducerFixtureLease(t, f)
	f.request.Initial = infrastartup.InitialOperation{Kind: infrastartup.InitialMigrateOwn}
	source, err := CaptureInvocationSource(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	refusal := errors.New("fixture refuses native Start")
	starts := 0
	attempt, err := source.establishOutside(t.Context(), f.journal.store, f.request, f.host, producerNative{
		start: func(*exec.Cmd) error { starts++; return refusal },
	})
	ownProducerAttempt(t, attempt)
	if !errors.Is(err, refusal) || attempt == nil || attempt.Reference().Sequence != 1 || attempt.NativeCompletion() != nil {
		t.Fatalf("failed Start lost accepted attempt: %v", err)
	}
	intent, err := f.journal.readIntent(t.Context(), 1)
	if err != nil || intent.Inputs.Initial != (infrastartup.InitialOperation{Kind: infrastartup.InitialMigrateOwn}) {
		t.Fatalf("source changed accepted purpose: %v", err)
	}
	joined, err := source.EstablishOutside(t.Context(), f.journal.store, f.request, f.host)
	ownProducerAttempt(t, joined)
	if err != nil || joined == nil || joined.Reference() != attempt.Reference() || starts != 1 || f.host.calls != 1 {
		t.Fatalf("same acceptance launched again: starts=%d prepare=%d err=%v", starts, f.host.calls, err)
	}
	if err = attempt.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = f.journal.store.PinRootContext(t.Context()); err != nil {
		t.Fatalf("source closed borrowed target store: %v", err)
	}
}

func TestProducerOutsideStarterOwnsCapturedEnvironment(t *testing.T) {
	requireComponentEntryTestHost(t)
	environment := os.Environ()
	environment = append(environment, "PRODUCER_CAPTURE_FIXTURE=original")
	starter, err := captureOutsideProducer(t.Context(), environment)
	if err != nil {
		t.Fatal(err)
	}
	environment[len(environment)-1] = "PRODUCER_CAPTURE_FIXTURE=changed"
	if !slices.Contains(starter.environment, "PRODUCER_CAPTURE_FIXTURE=original") || slices.Contains(starter.environment, "PRODUCER_CAPTURE_FIXTURE=changed") {
		t.Fatal("starter borrowed mutable caller environment")
	}
}

func TestProducerResidentSnapshotUsesSharedAcceptanceWithoutSourceGuards(t *testing.T) {
	requireComponentEntryTestHost(t)
	source := newOwnerServerFixture(t, &ownerServerTestHost{})
	starter, err := source.entry.captureOwnerProducer(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	target := producerFixture(t)
	releaseProducerFixtureLease(t, target)
	refused := errors.New("fixture refuses native Start after durable acceptance")
	starts := 0
	prepare := func(ctx context.Context, store *taskdir.Store) (string, error) {
		if !source.entry.mu.TryLock() {
			t.Fatal("source resident guard retained across target work")
		}
		source.entry.mu.Unlock()
		if leaseErr := source.entry.lease.WithHeld(ctx, func() error { return nil }); leaseErr != nil {
			return "", leaseErr
		}
		return target.host.PrepareOutsideRunner(ctx, store)
	}
	attempt, err := establishCaptured(t.Context(), target.journal.store, target.request,
		capturedEstablishment{starter: starter, prepare: prepare}, producerNative{start: func(*exec.Cmd) error {
			starts++
			return refused
		}})
	ownProducerAttempt(t, attempt)
	if !errors.Is(err, refused) || starts != 1 || attempt == nil || attempt.Reference() == (infrastartup.StartupReference{}) {
		t.Fatalf("shared acceptance/start ownership: starts=%d err=%v", starts, err)
	}
	intent := source.entry.operation.Intent()
	if attempt.intent.Inputs.RootID == intent.Inputs.RootID || attempt.NativeCompletion() != nil {
		t.Fatal("target used source identity or invented a native child after refused Start")
	}
}

func TestProducerResidentSnapshotRequiresActualOpenGrant(t *testing.T) {
	requireComponentEntryTestHost(t)
	source := newOwnerServerFixture(t, &ownerServerTestHost{})
	source.entry.mu.Lock()
	grant := source.entry.grant
	source.entry.grant = nil
	source.entry.mu.Unlock()
	if _, err := source.entry.captureOwnerProducer(t.Context()); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("ungranted entry minted a starter: %v", err)
	}
	source.entry.mu.Lock()
	source.entry.grant = grant
	source.entry.mu.Unlock()
	if err := source.server.stopAcceptAndDrain(t.Context()); err != nil {
		t.Fatal(err)
	}
	source.server = nil
	if err := source.entry.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := source.entry.captureOwnerProducer(t.Context()); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed resident minted a starter: %v", err)
	}
}

func TestProducerSameRootOwnerRequestRefusedBeforeTargetPreparation(t *testing.T) {
	requireComponentEntryTestHost(t)
	source := newOwnerServerFixture(t, &ownerServerTestHost{})
	before, err := controlRecordNames(t.Context(), source.entry.journal.control)
	if err != nil {
		t.Fatal(err)
	}
	request := source.request(t, ownerframe.OwnerEnsureOther)
	// A different claimed ID passes the wire's same-owner rejection. The actual
	// source path must still fail target pin validation after authentication.
	request.Target = infraorigin.Record{Root: source.root, RootID: strings.Repeat("f", 32)}
	request.Context = source.entry.operation.defaultContextReference()
	source.start()
	connection := source.dial(t)
	if err = ownerframe.WriteOwnerFrame(connection, request); err != nil {
		t.Fatal(err)
	}
	reply := readServerReply(t, connection)
	if reply.Code != ownerframe.OwnerFault || reply.Startup != (infrastartup.StartupReference{}) {
		t.Fatalf("same-root owner request reached target establishment: %+v", reply)
	}
	after, err := controlRecordNames(t.Context(), source.entry.journal.control)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(before)
	slices.Sort(after)
	if !slices.Equal(before, after) {
		t.Fatal("same-root owner request changed target journal")
	}
}

func TestProducerResidentSnapshotRevalidatesPublishedEndpoint(t *testing.T) {
	requireComponentEntryTestHost(t)
	source := newOwnerServerFixture(t, &ownerServerTestHost{})
	path := source.entry.endpoint.Identity().Path
	moved := path + ".fixture-displaced"
	if err := os.Rename(path, moved); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Rename(moved, path); err != nil {
			t.Errorf("restore owned endpoint before resident cleanup: %v", err)
		}
	})
	starter, err := source.entry.captureOwnerProducer(t.Context())
	if err == nil || starter.environment != nil {
		t.Fatalf("missing canonical endpoint minted a starter: %v", err)
	}
}
