package infrastructure

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"maps"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerwire"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/wirefixture"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

type upgradeTestHost struct {
	EntryHost
	execute func(context.Context, Operation, infralaunch.LaunchContext, infraupgrade.UpgradeRequest, ResidentGuards, DaemonWaitOwner) (infraupgrade.UpgradeOutcome, error)
}

func (h upgradeTestHost) UpgradeOwnRoot(ctx context.Context, op Operation, selected infralaunch.LaunchContext, request infraupgrade.UpgradeRequest, guards ResidentGuards, waits DaemonWaitOwner) (infraupgrade.UpgradeOutcome, error) {
	return h.execute(ctx, op, selected, request, guards, waits)
}

func upgradeRequestFixture(t *testing.T, f *ownerServerFixture, action infraupgrade.UpgradeAction) ownerframe.OwnerUpgradeRequest {
	t.Helper()
	legacy := f.request(t, ownerframe.OwnerStatus)
	return ownerframe.OwnerUpgradeRequest{
		Protocol: 5, RootID: legacy.RootID, Owner: legacy.Owner,
		PublicationSHA256: legacy.PublicationSHA256, Client: legacy.Client, Deadline: legacy.Deadline,
		Request: infraupgrade.UpgradeRequest{Action: action, Context: f.entry.operation.defaultContextReference()},
	}
}

func readUpgradeReply(t *testing.T, f *ownerServerFixture, request ownerframe.OwnerUpgradeRequest) ownerframe.OwnerUpgradeReply {
	t.Helper()
	connection := f.dial(t)
	if err := ownerframe.WriteOwnerFrame(connection, request); err != nil {
		t.Fatal(err)
	}
	reply, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerUpgradeReply](bufio.NewReader(connection))
	if err != nil {
		t.Fatal(err)
	}
	if reply.Subject() != request {
		t.Fatal("v5 changed an authenticated request subject")
	}
	return reply
}

func TestAbandonRequiresAnExactPreparedSubject(t *testing.T) {
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{}, ownerServerFixtureSelection{initial: infrastartup.InitialUpgradePreflight})
	req := upgradeRequestFixture(t, f, "upgrade-abandon")
	for _, invalid := range []string{"", "upgrade-v1:", strings.Repeat("a", 32)} {
		req.Request.OperationID = infraupgrade.UpgradeOperationID(invalid)
		if req.Validate() == nil {
			t.Fatalf("accepted invalid abandonment subject %q", invalid)
		}
	}
	req.Request.OperationID = infraupgrade.UpgradeOperationID("upgrade-v1:" + strings.Repeat("a", 32))
	if err := req.Validate(); err != nil {
		t.Fatalf("cannot ask the authenticated owner to abandon an exact preparation: %v", err)
	}
}

func TestUpgradePreflightCompletesWithoutLegacyOutcomeOrHostEffects(t *testing.T) {
	var calls atomic.Int32
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{ensure: func(context.Context, Operation, infralaunch.LaunchContext, infraobservation.DaemonStartGuard, DaemonWaitOwner) (infradisposition.Disposition, error) {
		calls.Add(1)
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}}, ownerServerFixtureSelection{initial: infrastartup.InitialUpgradePreflight})
	before := producerBudgetTree(t, f.root)
	if disposition, err := f.server.prepareInitial(t.Context()); err != nil || disposition != (infradisposition.Disposition{}) {
		t.Fatalf("passive initial preflight: disposition=%+v err=%v", disposition, err)
	}
	if calls.Load() != 0 || f.server.result.Read().Outcome != (infrapreparation.PreparationOutcome{}) || f.server.result.Terminal() || f.server.restarts.Active() {
		t.Fatal("preflight entered legacy preparation or invented an outcome")
	}
	select {
	case <-f.server.result.Done():
	default:
		t.Fatal("preflight failed to wake shared initial waiters")
	}
	if !maps.Equal(before, producerBudgetTree(t, f.root)) {
		t.Fatal("initial preflight changed root bytes, modes or modification times")
	}
	if got := f.server.observeUpgradePreflight(); got.State != infraupgrade.UpgradePreflightPassed {
		t.Fatalf("preflight did not pass: %+v", got)
	}
}

func TestUpgradePreflightFailureClosesWaitersWithoutLegacySuccess(t *testing.T) {
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{}, ownerServerFixtureSelection{initial: infrastartup.InitialUpgradePreflight})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := f.server.prepareInitial(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("failed preflight lost its cause: %v", err)
	}
	select {
	case <-f.server.result.Done():
	default:
		t.Fatal("failed preflight stranded initial waiters")
	}
	if got := f.server.observeUpgradePreflight(); got.State != infraupgrade.UpgradePreflightFailed || f.server.result.Read().Outcome != (infrapreparation.PreparationOutcome{}) || !errors.Is(f.server.preflightError, context.Canceled) {
		t.Fatalf("failed preflight became legacy success: %+v", got)
	}
}

func TestUpgradePreflightLegacySelectorReturnsPromptNonSuccess(t *testing.T) {
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{}, ownerServerFixtureSelection{initial: infrastartup.InitialUpgradePreflight})
	f.start()
	for _, completed := range []bool{false, true} {
		if completed {
			if _, err := f.server.prepareInitial(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		request := f.request(t, ownerframe.OwnerEnsureOwn)
		request.InitialResultFor = request.Owner
		connection := f.dial(t)
		if err := ownerframe.WriteOwnerFrame(connection, request); err != nil {
			t.Fatal(err)
		}
		reply := readServerReply(t, connection)
		if reply.Code != ownerframe.OwnerRefused && reply.Code != ownerframe.OwnerIncompatible || reply.Disposition != (infradisposition.Disposition{}) {
			t.Fatalf("preflight legacy replay reported success/pending: %+v", reply)
		}
	}
}

func TestUpgradePreflightCallerLossPreservesIndependentLegacyPreparation(t *testing.T) {
	for _, initial := range []infrastartup.InitialOperationKind{infrastartup.InitialEnsureOwn, infrastartup.InitialUpgradePreflight} {
		t.Run(string(initial), func(t *testing.T) { checkIndependentLegacyPreparation(t, initial) })
	}
}

func checkIndependentLegacyPreparation(t *testing.T, initial infrastartup.InitialOperationKind) {
	t.Helper()
	var calls atomic.Int32
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{ensure: func(context.Context, Operation, infralaunch.LaunchContext, infraobservation.DaemonStartGuard, DaemonWaitOwner) (infradisposition.Disposition, error) {
		calls.Add(1)
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}}, ownerServerFixtureSelection{initial: initial})
	if _, err := f.server.prepareInitial(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantInitialCalls := int32(1)
	if initial == infrastartup.InitialUpgradePreflight {
		wantInitialCalls = 0
	}
	if calls.Load() != wantInitialCalls {
		t.Fatal("passive birth automatically prepared the supervisor")
	}
	// No v5 request follows birth: the initiating upgrade caller disappeared.
	// A later independently authenticated ordinary caller retains v4 authority.
	f.start()
	request := f.request(t, ownerframe.OwnerEnsureOwn)
	connection := f.dial(t)
	if err := ownerframe.WriteOwnerFrame(connection, request); err != nil {
		t.Fatal(err)
	}
	reply := readServerReply(t, connection)
	if reply.Code != ownerframe.OwnerOK || reply.Disposition.Kind != infradisposition.DispositionWarmReuse || calls.Load() != wantInitialCalls+1 {
		t.Fatalf("birth history stranded independent ordinary work: code=%s host_calls=%d", reply.Code, calls.Load())
	}
	request.PublicationSHA256 = strings.Repeat("f", 64)
	unauthenticated := f.dial(t)
	if err := ownerframe.WriteOwnerFrame(unauthenticated, request); err != nil {
		t.Fatal(err)
	}
	refusal, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerReply](bufio.NewReader(unauthenticated))
	if err != nil || refusal.Code != ownerframe.OwnerRefused || calls.Load() != wantInitialCalls+1 {
		t.Fatalf("unauthenticated v4 request changed legacy refusal/effects: code=%s host_calls=%d err=%v", refusal.Code, calls.Load(), err)
	}
}

func TestUpgradeMutationsRequirePassedInitialGateAndTypedHost(t *testing.T) {
	for _, initial := range []infrastartup.InitialOperationKind{infrastartup.InitialUpgradePreflight, infrastartup.InitialEnsureOwn} {
		t.Run(string(initial), func(t *testing.T) { checkUpgradeInitialGate(t, initial) })
	}
}

func checkUpgradeInitialGate(t *testing.T, initial infrastartup.InitialOperationKind) {
	t.Helper()
	var calls atomic.Int32
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{}, ownerServerFixtureSelection{initial: initial})
	f.server.host = checkedUpgradeFixtureHost(t, f, &calls)
	f.start()
	request := upgradeRequestFixture(t, f, infraupgrade.UpgradeEnsure)
	if reply := readUpgradeReply(t, f, request); reply.Outcome.Condition != infraupgrade.UpgradePending || calls.Load() != 0 {
		t.Fatalf("pending initial gate admitted mutation: %+v calls=%d", reply, calls.Load())
	}
	if _, err := f.server.prepareInitial(t.Context()); err != nil {
		t.Fatal(err)
	}
	reader := contextPassiveReader(t, f.entry.journal)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if passed, err := infraclient.ProbeBoundUpgrade(ctx, reader, request.Owner); err != nil || passed.State != infraupgrade.UpgradePreflightPassed || calls.Load() != 0 {
		t.Fatalf("status was effectful or failed: %+v err=%v", passed, err)
	}
	outcome, err := infraclient.RequestBoundUpgrade(ctx, reader, request.Owner, infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeEnsure})
	if err != nil || outcome.Condition != infraupgrade.UpgradeOK || calls.Load() != 1 {
		t.Fatalf("ordinary/preflight born owner failed later upgrade: %+v calls=%d err=%v", outcome, calls.Load(), err)
	}
}

func checkedUpgradeFixtureHost(t *testing.T, f *ownerServerFixture, calls *atomic.Int32) upgradeTestHost {
	t.Helper()
	return upgradeTestHost{EntryHost: f.server.host, execute: func(ctx context.Context, op Operation, selected infralaunch.LaunchContext, request infraupgrade.UpgradeRequest, guards ResidentGuards, waits DaemonWaitOwner) (infraupgrade.UpgradeOutcome, error) {
		calls.Add(1)
		if _, finite := ctx.Deadline(); !finite || op.Intent() != f.entry.operation.Intent() || selected.Root != f.root || guards != f.entry.grant || waits != f.server.waits || request.Action != infraupgrade.UpgradeEnsure {
			t.Error("upgrade host lost the checked resident/request subjects")
		}
		return infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeOK, Disposition: infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}}, nil
	}}
}

func TestUpgradeFailedOrdinaryPreparationNeverPassesGate(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{ensure: func(context.Context, Operation, infralaunch.LaunchContext, infraobservation.DaemonStartGuard, DaemonWaitOwner) (infradisposition.Disposition, error) {
		return infradisposition.Disposition{}, errors.New("initial preparation failed")
	}})
	var calls atomic.Int32
	f.server.host = upgradeTestHost{EntryHost: f.server.host, execute: func(context.Context, Operation, infralaunch.LaunchContext, infraupgrade.UpgradeRequest, ResidentGuards, DaemonWaitOwner) (infraupgrade.UpgradeOutcome, error) {
		calls.Add(1)
		return infraupgrade.UpgradeOutcome{}, nil
	}}
	if _, err := f.server.prepareInitial(t.Context()); err == nil {
		t.Fatal("fixture initial preparation unexpectedly passed")
	}
	f.start()
	if reply := readUpgradeReply(t, f, upgradeRequestFixture(t, f, infraupgrade.UpgradeEnsure)); reply.Outcome.Condition != infraupgrade.UpgradeRefused || calls.Load() != 0 {
		t.Fatalf("failed initial preparation admitted upgrade: %+v calls=%d", reply, calls.Load())
	}
}

func TestUpgradeMissingHostReturnsExplicitUnsupported(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	if _, err := f.server.prepareInitial(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.start()
	if reply := readUpgradeReply(t, f, upgradeRequestFixture(t, f, infraupgrade.UpgradeStatus)); reply.Outcome.Condition != infraupgrade.UpgradeUnsupported || reply.Outcome.ReasonCode != "owner_upgrade_unsupported" {
		t.Fatalf("missing host silently accepted upgrade: %+v", reply)
	}
}

func TestUpgradeWireIsStrictAndCannotAliasLegacySubjects(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	request := upgradeRequestFixture(t, f, infraupgrade.UpgradeStatus)
	var buffer bytes.Buffer
	if err := ownerframe.WriteOwnerFrame(&buffer, request); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{`,"initial_result_for":{}`, `,"source":{}`, `,"initial_operation":{"kind":"upgrade-preflight"}`, `,"restart_from":{}`} {
		data := append(bytes.TrimSuffix(bytes.TrimSpace(buffer.Bytes()), []byte("}")), []byte(suffix+"}\n")...)
		if decoded, err := ownerframe.DecodeOwnerFrame[ownerframe.OwnerUpgradeRequest](data); err == nil || decoded != (ownerframe.OwnerUpgradeRequest{}) {
			t.Fatalf("v5 accepted forbidden legacy subject %s: %+v %v", suffix, decoded, err)
		}
	}
	legacy := f.request(t, ownerframe.OwnerEnsureOther)
	legacy.Target = infraorigin.Record{Root: "/other-root", RootID: strings.Repeat("f", 32)}
	legacy.Context = request.Request.Context
	legacy.Initial = infrastartup.InitialOperation{Kind: infrastartup.InitialUpgradePreflight}
	if err := legacy.Validate(); err == nil {
		t.Fatal("v4 acquired the new preflight startup behavior")
	}
	request.Request.Action, request.Request.OperationID = infraupgrade.UpgradeComplete, infraupgrade.UpgradeOperationID("upgrade-v1:"+strings.Repeat("a", 32))
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
	reply := ownerframe.UpgradeReply(request, infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradePending, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}})
	if err := reply.Validate(); err != nil {
		t.Fatal(err)
	}
	reply.Request.OperationID = "not-an-operation"
	if err := reply.Validate(); err == nil {
		t.Fatal("v5 reply accepted a malformed operation echo")
	}
	if _, err := infraupgrade.ParseUpgradeOperationID("upgrade-v1:" + strings.Repeat("A", 32)); err == nil {
		t.Fatal("operation ID parser accepted noncanonical bytes")
	}
	if err := (infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeOK, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}, Report: infraupgrade.UpgradeReport{OperationID: infraupgrade.UpgradeOperationID("upgrade-v1:" + strings.Repeat("a", 32)), Mode: infraupgrade.UpgradeReactive, Phase: infraupgrade.UpgradeDraining, Predecessor: supervisorref.SupervisorRef{}}}).Validate(); err == nil {
		t.Fatal("upgrade report invented a predecessor")
	}
}

func TestUpgradeAuthenticationAndContextFailuresHaveNoHostEffects(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	if _, err := f.server.prepareInitial(t.Context()); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	f.server.host = upgradeTestHost{EntryHost: f.server.host, execute: func(context.Context, Operation, infralaunch.LaunchContext, infraupgrade.UpgradeRequest, ResidentGuards, DaemonWaitOwner) (infraupgrade.UpgradeOutcome, error) {
		calls.Add(1)
		return infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeOK, Disposition: infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}}, nil
	}}
	f.start()
	for _, mismatch := range []string{"root", "startup", "publication", "client", "context"} {
		request := upgradeRequestFixture(t, f, infraupgrade.UpgradeEnsure)
		switch mismatch {
		case "root":
			request.RootID = strings.Repeat("f", 32)
		case "startup":
			request.Owner.IntentSHA256 = strings.Repeat("f", 64)
		case "publication":
			request.PublicationSHA256 = strings.Repeat("f", 64)
		case "client":
			request.Client.StartToken = "foreign-incarnation"
		case "context":
			request.Request.Context.SHA256 = strings.Repeat("f", 64)
		}
		connection := f.dial(t)
		if err := ownerframe.WriteOwnerFrame(connection, request); err != nil {
			t.Fatal(err)
		}
		reply, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerUpgradeReply](bufio.NewReader(connection))
		if mismatch == "context" {
			if err != nil || reply.Outcome.Condition != infraupgrade.UpgradeRefused {
				t.Fatalf("context mismatch was not a known refusal: %+v %v", reply, err)
			}
		} else if err == nil {
			t.Fatalf("unauthenticated %s received a bound reply: %+v", mismatch, reply)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("foreign request reached the upgrade host")
	}
}

func TestUpgradeLostAcknowledgmentDoesNotCancelOrReplayAcceptedWork(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	if _, err := f.server.prepareInitial(t.Context()); err != nil {
		t.Fatal(err)
	}
	entered, release, completed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	var calls atomic.Int32
	ctx, cancel := context.WithTimeout(t.Context(), 2*hanglimit.Duration)
	defer cancel()
	deadline, _ := ctx.Deadline()
	f.server.host = upgradeTestHost{EntryHost: f.server.host, execute: func(accepted context.Context, _ Operation, _ infralaunch.LaunchContext, _ infraupgrade.UpgradeRequest, _ ResidentGuards, _ DaemonWaitOwner) (infraupgrade.UpgradeOutcome, error) {
		calls.Add(1)
		if actual, finite := accepted.Deadline(); !finite || !actual.Equal(deadline) {
			t.Error("upgrade replaced the original control deadline")
		}
		close(entered)
		<-release
		if accepted.Err() != nil {
			t.Error("socket observer cancellation canceled accepted upgrade work")
		}
		close(completed)
		return infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeOK, Disposition: infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}}, nil
	}}
	f.start()
	reader := contextPassiveReader(t, f.entry.journal)
	reference, err := infrastartup.ReferenceStartup(f.entry.operation.Intent())
	if err != nil {
		t.Fatal(err)
	}
	returned := make(chan error, 1)
	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		outcome, contactErr := infraclient.RequestBoundUpgrade(ctx, reader, reference, infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeEnsure})
		if outcome != (infraupgrade.UpgradeOutcome{}) {
			contactErr = errors.Join(contactErr, errors.New("lost acknowledgment fabricated a verified result"))
		}
		returned <- contactErr
	}()
	defer func() { cancel(); unblock(); <-clientDone }()
	select {
	case <-entered:
	case <-time.After(hanglimit.Duration):
		t.Fatal("upgrade did not reach the accepted mutation edge")
	}
	cancel()
	requireCanceledUpgradeClient(t, returned)
	unblock()
	select {
	case <-completed:
	case <-time.After(hanglimit.Duration):
		t.Fatal("accepted work was not completed")
	}
	if err = f.server.stopAcceptAndDrain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("uncertain upgrade was replayed: calls=%d", calls.Load())
	}
}

func requireCanceledUpgradeClient(t *testing.T, returned <-chan error) {
	t.Helper()
	select {
	case err := <-returned:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("lost acknowledgement did not remain unknown/canceled: %v", err)
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("canceled client was not joined")
	}
}

type upgradeHostFaultCase struct {
	name      string
	condition infraupgrade.UpgradeCondition
	want      infraupgrade.UpgradeCondition
	fault     bool
	retained  bool
	named     bool
}

func TestUpgradeHostUnhandledErrorsOverridePendingWithoutLosingProgress(t *testing.T) {
	for _, test := range []upgradeHostFaultCase{
		{name: "handled-pending", condition: infraupgrade.UpgradePending, want: infraupgrade.UpgradePending},
		{name: "pending-with-fs-fault", condition: infraupgrade.UpgradePending, want: infraupgrade.UpgradeFault, fault: true},
		{name: "busy-with-retained-cleanup", condition: infraupgrade.UpgradeBusy, want: infraupgrade.UpgradeFault, fault: true, retained: true},
		{name: "named-record-fault", condition: infraupgrade.UpgradePending, want: infraupgrade.UpgradeFault, fault: true, named: true},
	} {
		t.Run(test.name, func(t *testing.T) { checkUpgradeHostFault(t, test) })
	}
}

func checkUpgradeHostFault(t *testing.T, test upgradeHostFaultCase) {
	t.Helper()
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	if _, err := f.server.prepareInitial(t.Context()); err != nil {
		t.Fatal(err)
	}
	progress := infraupgrade.UpgradeReport{
		OperationID: "upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Mode: infraupgrade.UpgradeReactive, Phase: infraupgrade.UpgradeDraining,
		Predecessor: supervisorref.SupervisorRef{ConfigPath: filepath.Join(f.root, "supervisor.yml"), ConfigDigest: wirefixture.OwnerWireDigest, Endpoint: "fixture-private-endpoint", ObservedVersion: "fixture-v1"},
	}
	fault := errors.New("independent filesystem or cleanup fault")
	var hostError error
	if test.fault {
		hostError = fault
	}
	if test.named {
		hostError = &controlfact.ControlFactError{ResourceKind: "inspection", ResourceID: wirefixture.OwnerWireRoot, FactKind: "evidence_file", Name: ".operation.lock", ReasonCode: "evidence_unreadable", NextAction: "inspect_evidence", Cause: fault}
	}
	if test.retained {
		hostError = &residentEntryCleanupError{entry: f.entry, cause: fault}
		f.expectedCleanupFault = fault
	}
	f.server.host = upgradeTestHost{EntryHost: f.server.host, execute: func(context.Context, Operation, infralaunch.LaunchContext, infraupgrade.UpgradeRequest, ResidentGuards, DaemonWaitOwner) (infraupgrade.UpgradeOutcome, error) {
		return infraupgrade.UpgradeOutcome{Condition: test.condition, Report: progress}, hostError
	}}
	f.start()
	reader := contextPassiveReader(t, f.entry.journal)
	reference, err := infrastartup.ReferenceStartup(f.entry.operation.Intent())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	outcome, err := infraclient.RequestBoundUpgrade(ctx, reader, reference, infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeEnsure})
	if err != nil || outcome.Condition != test.want || outcome.Report != progress {
		t.Fatalf("unhandled Host error was hidden as pending or lost progress: condition=%s want=%s progress=%+v err=%v", outcome.Condition, test.want, outcome.Report, err)
	}
	if f.server.isClosing() != test.retained {
		t.Fatal("retained cleanup fault did not preserve admission closure")
	}
	if test.named {
		assertUpgradeNamedFailure(t, outcome, f.server.diagnostic(), fault)
	}
	if test.retained {
		var retained *residentEntryCleanupError
		if !errors.As(f.server.fault(), &retained) || retained.entry != f.entry || !errors.Is(retained, fault) {
			t.Fatal("Host cleanup fault lost the actual owner graph")
		}
	}
}

func assertUpgradeNamedFailure(t *testing.T, outcome infraupgrade.UpgradeOutcome, retained, cause error) {
	t.Helper()
	expected := infraupgrade.UpgradeFailureFact{ResourceKind: "inspection", ResourceID: wirefixture.OwnerWireRoot, FactKind: "evidence_file", Name: ".operation.lock", ReasonCode: "evidence_unreadable", NextAction: "inspect_evidence"}
	if outcome.FailureFact != expected || !errors.Is(retained, cause) {
		t.Fatalf("named failure lost its diagnostic or private cause: fact=%+v retained=%v", outcome.FailureFact, retained)
	}
	wire, err := controlrecord.MarshalCanonical(outcome)
	if err != nil || bytes.Contains(wire, []byte(cause.Error())) {
		t.Fatalf("upgrade wire exposed unrestricted error text: %v", err)
	}
}

func TestUpgradeFailureFactRejectsUnsafeBoundaryData(t *testing.T) {
	valid := infraupgrade.UpgradeFailureFact{ResourceKind: "inspection", ResourceID: wirefixture.OwnerWireRoot, FactKind: "evidence_file", Name: ".operation.lock", ReasonCode: "evidence_unreadable", NextAction: "inspect_evidence"}
	for _, mutate := range []func(*infraupgrade.UpgradeFailureFact){
		func(f *infraupgrade.UpgradeFailureFact) { f.Name = "/private/record.json" },
		func(f *infraupgrade.UpgradeFailureFact) { f.Name = "record.json\ninherited-private-environment" },
		func(f *infraupgrade.UpgradeFailureFact) { f.ResourceID = "unvalidated target" },
		func(f *infraupgrade.UpgradeFailureFact) { f.FactKind = "unrestricted_diagnostic" },
	} {
		invalid := valid
		mutate(&invalid)
		if err := invalid.Validate(); err == nil {
			t.Fatalf("unsafe upgrade fact accepted: %+v", invalid)
		}
	}
	outcome := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradePending, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}, FailureFact: valid}
	if err := outcome.Validate(); err == nil {
		t.Fatal("failure diagnostic was accepted as pending or permission")
	}
	outcome.Condition = infraupgrade.UpgradeFault
	if err := outcome.Validate(); err != nil {
		t.Fatalf("bounded fault projection refused: %v", err)
	}
	legacy := wirefixture.OwnerRequestFixture()
	request := ownerframe.OwnerUpgradeRequest{Protocol: ownerwire.UpgradeProtocol, RootID: legacy.RootID, Owner: legacy.Owner, PublicationSHA256: legacy.PublicationSHA256, Client: legacy.Client, Deadline: legacy.Deadline, Request: infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeStatus, Context: infralaunch.LaunchContextReference{SHA256: wirefixture.OwnerWireDigest}}}
	if err := request.Validate(); err != nil {
		t.Fatalf("passive request fixture was invalid: %v", err)
	}
	if err := ownerframe.UpgradeReply(request, outcome).Validate(); err == nil {
		t.Fatal("passive preflight accepted a hook failure diagnostic")
	}
}
