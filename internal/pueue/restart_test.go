package pueue

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/processid"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/restartrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/ownerpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartview"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// The real private store is prepared without starting a daemon. Recorded
// process identities exercise journal validation, not native closure claims.
func runtimeRestartJournalFixture(t *testing.T) (generationGuardFixture, restartstate.RuntimeRestartReference) {
	t.Helper()
	fixture := newGenerationGuardFixture(t)
	fixture.client.options.ControlOwnerExecutable = ownerpath.Executable(t)
	if err := publishPrivateSupervisorBindingIfAbsentContext(t.Context(), fixture.root, fixture.client.Binding(), allowPrivateGenerationForTest{}); err != nil {
		t.Fatal(err)
	}
	if err := publishPrivateDaemonIdentityContext(t.Context(), fixture.base, fixture.client.Binding(), allowPrivateGenerationForTest{}); err != nil {
		t.Fatal(err)
	}
	from := runtimeRestartTestReference(t, fixture.root, 1)
	fixture.client.options.PrivateRuntimeRestartAuthorizer = func(_ context.Context, root string, reference restartstate.RuntimeRestartReference, binding supervisorref.SupervisorRef, _ []queuestatus.Job) error {
		if root != fixture.root || reference != from || binding != fixture.client.Binding() {
			return restartstate.ErrPrivateRuntimeRestartAuthorization
		}
		return nil
	}
	return fixture, from
}

func runtimeRestartTestReference(t *testing.T, root string, sequence int) restartstate.RuntimeRestartReference {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "root.json"))
	if err != nil {
		t.Fatal(err)
	}
	var identity rootrecord.RootRecord
	if err = controlrecord.DecodeStrict(data, &identity); err != nil {
		t.Fatal(err)
	}
	return restartstate.RuntimeRestartReference(fmt.Sprintf("v1:%s:%d:%032x:%s", identity.RootID, sequence, sequence, strings.Repeat("a", 64)))
}

func acceptRuntimeRestartTest(t *testing.T, fixture generationGuardFixture, from restartstate.RuntimeRestartReference) restartrecord.Record {
	t.Helper()
	var accepted restartrecord.Record
	err := WithExistingBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		var err error
		accepted, err = fixture.client.acceptPrivateRuntimeRestart(ctx, fixture.root, from, processid.Identity{PID: 101, StartToken: "recorded-old"}, false, nil)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return accepted
}

func TestRuntimeRestartJournalFencesGenericConsumers(t *testing.T) {
	fixture, from := runtimeRestartJournalFixture(t)
	acceptRuntimeRestartTest(t, fixture, from)
	path := bootstraprecord.Path(fixture.root)
	before := fixturefiles.Read(t, path)
	observation, observationErr := restartview.Observe(t.Context(), fixture.root, from)
	if observationErr != nil || observation.From != from || observation.Phase != restartstate.RuntimeRestartRequested || observation.Binding != fixture.client.Binding() {
		t.Fatalf("accepted runtime observation = %+v, %v", observation, observationErr)
	}
	assertRuntimeRestartFenceKinds(t, fixture)
	if err := clearPrivateBootstrapPending(fixture.root); err != nil {
		t.Fatal(err)
	}
	if after := fixturefiles.Read(t, path); !bytes.Equal(before, after) {
		t.Fatal("generic clear removed runtime intent")
	}
	assertRuntimeRestartGenericMutationFences(t, fixture)
	assertRuntimeRestartAdmissionFences(t, fixture)
	if after := fixturefiles.Read(t, path); !bytes.Equal(before, after) {
		t.Fatal("refused generic operations changed runtime intent")
	}
}

func assertRuntimeRestartFenceKinds(t *testing.T, fixture generationGuardFixture) {
	t.Helper()
	if pending, err := restartview.Pending(t.Context(), fixture.root); err != nil || !pending {
		t.Fatalf("runtime fence = %t, %v", pending, err)
	}
	if pending, err := bootstraprecord.LegacyPending(fixture.root); err != nil || pending {
		t.Fatalf("runtime fence granted legacy repair = %t, %v", pending, err)
	}
}

func assertRuntimeRestartGenericMutationFences(t *testing.T, fixture generationGuardFixture) {
	t.Helper()
	err := WithExistingBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		operations := []func() error{
			func() error { return markPrivateBootstrapPendingWithinCommit(ctx, fixture.root) },
			func() error { return fixture.client.StartPrivate(ctx, fixture.root) },
			func() error {
				return publishPrivateDaemonIdentityContext(ctx, fixture.base, fixture.client.Binding(), allowPrivateGenerationForTest{})
			},
			func() error {
				_, reconciliationErr := ReconcilePublishedPrivatePairAttemptWithLock(ctx, fixture.root, func(context.Context) (string, string, error) {
					t.Error("runtime fence reached replacement selection")
					return "", "", protocol.ErrConfiguration
				}, Options{})
				return reconciliationErr
			},
		}
		for _, operation := range operations {
			if operationErr := operation(); !errors.Is(operationErr, restartstate.ErrPrivateRuntimeRestartPending) {
				return fmt.Errorf("runtime fence bypassed: %w", operationErr)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func assertRuntimeRestartAdmissionFences(t *testing.T, fixture generationGuardFixture) {
	t.Helper()
	if err := CheckPrivateAdmissionRuntime(t.Context(), fixture.root, fixture.client.Binding()); !errors.Is(err, restartstate.ErrPrivateRuntimeRestartPending) || errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("early runtime admission = %v", err)
	}
	if complete, err := generationhistory.Complete(fixture.root, fixture.client.Binding()); complete || !errors.Is(err, restartstate.ErrPrivateRuntimeRestartPending) {
		t.Fatalf("final generation completion = %t, %v", complete, err)
	}
}

func TestRuntimeRestartAcceptanceRequiresLiveAuthority(t *testing.T) {
	denied := errors.New("restart owner refused")
	for _, fault := range []string{"missing-authorizer", "authorizer-refused", "missing-generation", "generation-refused", "missing-ex", "expired-ex"} {
		t.Run(fault, func(t *testing.T) {
			fixture, from := runtimeRestartJournalFixture(t)
			ctx := t.Context()
			expected := error(protocol.ErrBinding)
			switch fault {
			case "missing-authorizer":
				fixture.client.options.PrivateRuntimeRestartAuthorizer = nil
				expected = restartstate.ErrPrivateRuntimeRestartAuthorization
			case "authorizer-refused":
				fixture.client.options.PrivateRuntimeRestartAuthorizer = func(context.Context, string, restartstate.RuntimeRestartReference, supervisorref.SupervisorRef, []queuestatus.Job) error {
					return denied
				}
				expected = denied
			case "missing-generation":
				fixture.client.options.PrivateGenerationGuard = nil
				expected = ErrInfrastructureOwnerRequired
			case "generation-refused":
				fixture.client.options.PrivateGenerationGuard = generationGuardFunc(func(context.Context, string, func() error) error { return denied })
				expected = denied
			case "missing-ex":
			case "expired-ex":
				if err := WithExistingBootstrapLockContext(t.Context(), fixture.root, func(locked context.Context) error { ctx = locked; return nil }); err != nil {
					t.Fatal(err)
				}
			}
			attempt := func(locked context.Context) error {
				_, err := fixture.client.acceptPrivateRuntimeRestart(locked, fixture.root, from, processid.Identity{PID: 101, StartToken: "recorded-old"}, false, nil)
				return err
			}
			var err error
			if fault == "missing-ex" || fault == "expired-ex" {
				err = attempt(ctx)
			} else {
				err = WithExistingBootstrapLockContext(ctx, fixture.root, attempt)
			}
			if !errors.Is(err, expected) {
				t.Fatalf("unauthorized restart = %v, want %v", err, expected)
			}
			if _, err := os.Stat(bootstraprecord.Path(fixture.root)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unauthorized restart wrote intent: %v", err)
			}
		})
	}
}

func TestRuntimeRestartAcceptancePreservesCompetingTransitions(t *testing.T) {
	for _, transition := range []string{"migration", "recovery", "identity-publication"} {
		t.Run(transition, func(t *testing.T) {
			fixture, from := runtimeRestartJournalFixture(t)
			installRuntimeRestartCompetingTransition(t, fixture, transition)
			before := fixturefiles.Tree(t, fixture.root)
			err := WithExistingBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
				_, acceptanceErr := fixture.client.acceptPrivateRuntimeRestart(ctx, fixture.root, from, processid.Identity{PID: 101, StartToken: "recorded-old"}, false, nil)
				return acceptanceErr
			})
			var classified *restartstate.PrivateRuntimeRestartError
			if !errors.As(err, &classified) || classified.ReasonCode != "competing_transition" {
				t.Fatalf("competing %s was accepted: %v", transition, err)
			}
			if _, err := os.Stat(bootstraprecord.Path(fixture.root)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("competing transition acquired runtime intent: %v", err)
			}
			if after := fixturefiles.Tree(t, fixture.root); !reflect.DeepEqual(before, after) {
				t.Fatal("refused runtime acceptance changed competing transition")
			}
		})
	}
}

func installRuntimeRestartCompetingTransition(t *testing.T, fixture generationGuardFixture, transition string) {
	t.Helper()
	switch transition {
	case "migration":
		if err := publishPrivateMigrationState(fixture.base, fixture.record); err != nil {
			t.Fatal(err)
		}
	case "recovery":
		if err := fixture.client.PersistPrivateRecoveryBindingContext(t.Context(), fixture.root); err != nil {
			t.Fatal(err)
		}
		record, found, err := recoverybinding.Read(fixture.root)
		if err != nil || !found {
			t.Fatalf("recovery fixture unavailable: found=%t err=%v", found, err)
		}
		data, err := controlrecord.MarshalCanonical(recoverybinding.Publication{SchemaVersion: task.SchemaVersion, Binding: record})
		if err != nil {
			t.Fatal(err)
		}
		if err = recordfile.Publish(fixture.base, recoverybinding.PendingRecordPath(fixture.root), data); err != nil {
			t.Fatal(err)
		}
	case "identity-publication":
		data, err := controlrecord.MarshalCanonical(identityrecord.Publication{SchemaVersion: task.SchemaVersion, Binding: fixture.client.Binding()})
		if err != nil {
			t.Fatal(err)
		}
		if err = recordfile.Publish(fixture.base, identityrecord.PublicationPath(fixture.root), data); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("unknown competing transition %q", transition)
	}
}

func TestRuntimeRestartAcceptanceDistinguishesRetainedRecoveryAlias(t *testing.T) {
	for _, condition := range []string{"quiescent-current", "malformed", "foreign"} {
		t.Run(condition, func(t *testing.T) {
			fixture, from := runtimeRestartJournalFixture(t)
			if err := fixture.client.PersistPrivateRecoveryBindingContext(t.Context(), fixture.root); err != nil {
				t.Fatal(err)
			}
			mutateRuntimeRestartAliasFixture(t, fixture, condition)
			aliasBefore := fixturefiles.Read(t, recoverybinding.RecordPath(fixture.root))
			configBefore := fixturefiles.Read(t, recoverybinding.ConfigPath(fixture.root))
			err := WithExistingBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
				_, acceptanceErr := fixture.client.acceptPrivateRuntimeRestart(ctx, fixture.root, from, processid.Identity{PID: 101, StartToken: "recorded-old"}, false, nil)
				return acceptanceErr
			})
			assertRuntimeRestartAliasAcceptance(t, fixture, from, condition, err)
			if !bytes.Equal(aliasBefore, fixturefiles.Read(t, recoverybinding.RecordPath(fixture.root))) ||
				!bytes.Equal(configBefore, fixturefiles.Read(t, recoverybinding.ConfigPath(fixture.root))) {
				t.Fatal("runtime restart changed alias authority or bytes")
			}
		})
	}
}

func mutateRuntimeRestartAliasFixture(t *testing.T, fixture generationGuardFixture, condition string) {
	t.Helper()
	switch condition {
	case "quiescent-current":
	case "malformed":
		if err := os.WriteFile(recoverybinding.RecordPath(fixture.root), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
	case "foreign":
		record, _, err := recoverybinding.Read(fixture.root)
		if err != nil {
			t.Fatal(err)
		}
		record.Supervisor.ConfigDigest = strings.Repeat("f", 64)
		fixturefiles.WriteRecord(t, recoverybinding.RecordPath(fixture.root), record)
	default:
		t.Fatalf("unknown recovery alias condition %q", condition)
	}
}

func assertRuntimeRestartAliasAcceptance(t *testing.T, fixture generationGuardFixture, from restartstate.RuntimeRestartReference, condition string, acceptanceErr error) {
	t.Helper()
	if condition != "quiescent-current" {
		if acceptanceErr == nil {
			t.Fatal("unresolved alias accepted runtime restart")
		}
		if _, err := os.Stat(bootstraprecord.Path(fixture.root)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unresolved alias acquired runtime intent: %v", err)
		}
		return
	}
	if acceptanceErr != nil {
		t.Fatalf("cleanup-only alias prevented quiescent restart: %v", acceptanceErr)
	}
	if observed, err := restartview.Observe(t.Context(), fixture.root, from); err != nil || observed.Phase != restartstate.RuntimeRestartRequested {
		t.Fatalf("cleanup-only alias restart observation: %+v, %v", observed, err)
	}
}

func runtimeRestartCompletedRecord(t *testing.T, fixture generationGuardFixture, from restartstate.RuntimeRestartReference) restartrecord.Record {
	t.Helper()
	return restartrecord.Record{
		From: from, Binding: fixture.client.Binding(), Phase: restartstate.RuntimeRestartReady,
		OldPID: 101, OldProcessStart: "recorded-old", Successor: runtimeRestartTestReference(t, fixture.root, 2),
		NewPID: 102, NewProcessStart: "recorded-new",
	}
}

func writeRuntimeRestartFixtureRecord(t *testing.T, root string, record bootstraprecord.Record) {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(bootstraprecord.Path(root), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRuntimeRestartCompletedReceiptIsBoundedAndNotBootstrapAuthority(t *testing.T) {
	fixture, from := runtimeRestartJournalFixture(t)
	completed := runtimeRestartCompletedRecord(t, fixture, from)
	writeRuntimeRestartFixtureRecord(t, fixture.root, bootstraprecord.Record{SchemaVersion: task.SchemaVersion, RuntimeRestart: &completed})
	before := fixturefiles.Read(t, bootstraprecord.Path(fixture.root))
	if pending, err := PrivateBootstrapPending(fixture.root); err != nil || pending {
		t.Fatalf("completed receipt blocks ordinary generation: %t, %v", pending, err)
	}
	if pending, err := restartview.Pending(t.Context(), fixture.root); err != nil || pending {
		t.Fatalf("completed receipt remains runtime pending: %t, %v", pending, err)
	}
	if err := clearPrivateBootstrapPending(fixture.root); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, fixturefiles.Read(t, bootstraprecord.Path(fixture.root))) {
		t.Fatal("generic clear discarded bounded receipt")
	}
	if observed, err := restartview.Observe(t.Context(), fixture.root, from); err != nil || observed.Phase != restartstate.RuntimeRestartReady {
		t.Fatalf("exact completed receipt unavailable: %+v, %v", observed, err)
	}
	next := completed.Successor
	fixture.client.options.PrivateRuntimeRestartAuthorizer = func(_ context.Context, _ string, got restartstate.RuntimeRestartReference, _ supervisorref.SupervisorRef, _ []queuestatus.Job) error {
		if got != next {
			return restartstate.ErrPrivateRuntimeRestartAuthorization
		}
		return nil
	}
	acceptRuntimeRestartTest(t, fixture, next)
	_, err := restartview.Observe(t.Context(), fixture.root, from)
	var classification *restartstate.PrivateRuntimeRestartError
	if !errors.Is(err, restartstate.ErrPrivateRuntimeRestartReferenceNotRetained) || !errors.As(err, &classification) || classification.ReasonCode != "restart_reference_not_retained" {
		t.Fatalf("superseded receipt asserted a result: %v", err)
	}
	if observed, err := restartview.Observe(t.Context(), fixture.root, next); err != nil || observed.Phase != restartstate.RuntimeRestartRequested {
		t.Fatalf("qualified next restart was not accepted once: %+v, %v", observed, err)
	}
}

func TestRuntimeRestartCompletedReceiptSupersessionRequiresQualifiedBootstrap(t *testing.T) {
	fixture, from := runtimeRestartJournalFixture(t)
	completed := runtimeRestartCompletedRecord(t, fixture, from)
	writeRuntimeRestartFixtureRecord(t, fixture.root, bootstraprecord.Record{SchemaVersion: task.SchemaVersion, RuntimeRestart: &completed})
	if err := markPrivateBootstrapPendingWithinCommit(t.Context(), fixture.root); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("unqualified bootstrap discarded receipt: %v", err)
	}
	denied := errors.New("resident revoked")
	err := WithExistingBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		return guardPrivateGeneration(ctx, fixture.root, generationGuardFunc(func(context.Context, string, func() error) error { return denied }), func() error {
			return markPrivateBootstrapPendingWithinCommit(ctx, fixture.root)
		})
	})
	if !errors.Is(err, denied) {
		t.Fatalf("revoked generation discarded receipt: %v", err)
	}
	if observed, observationErr := restartview.Observe(t.Context(), fixture.root, from); observationErr != nil || observed.Phase != restartstate.RuntimeRestartReady {
		t.Fatalf("denied supersession changed receipt: %+v, %v", observed, observationErr)
	}
	err = WithExistingBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		return guardPrivateGeneration(ctx, fixture.root, allowPrivateGenerationForTest{}, func() error {
			return markPrivateBootstrapPendingWithinCommit(ctx, fixture.root)
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if pending, err := bootstraprecord.LegacyPending(fixture.root); err != nil || !pending {
		t.Fatalf("qualified bootstrap was not published: %t, %v", pending, err)
	}
	if _, err := restartview.Observe(t.Context(), fixture.root, from); !errors.Is(err, restartstate.ErrPrivateRuntimeRestartReferenceNotRetained) {
		t.Fatalf("discarded maintenance proof was treated as retained: %v", err)
	}
}

func TestRuntimeRestartJournalStrictValidationPreservesLegacyProtocol(t *testing.T) {
	fixture, from := runtimeRestartJournalFixture(t)
	valid := runtimeRestartCompletedRecord(t, fixture, from)
	for _, fault := range []string{"both-purposes", "unknown-phase", "same-successor", "missing-ready-process", "reused-incarnation", "foreign-binding"} {
		t.Run(fault, func(t *testing.T) {
			bootstrap := runtimeRestartRecordFault(t, fixture.root, valid, fault)
			writeRuntimeRestartFixtureRecord(t, fixture.root, bootstrap)
			if _, _, err := bootstraprecord.Read(fixture.root); err == nil {
				t.Fatal("invalid runtime intent was accepted")
			}
			if _, err := restartview.Pending(t.Context(), fixture.root); err == nil {
				t.Fatal("invalid runtime intent was treated as absence")
			}
		})
	}
	writeRuntimeRestartFixtureRecord(t, fixture.root, bootstraprecord.Record{SchemaVersion: task.SchemaVersion, RuntimeRestart: &valid})
	var legacy struct {
		SchemaVersion int                                `json:"schema_version"`
		Restart       *bootstraprecord.PairRestartIntent `json:"restart,omitempty"`
	}
	if err := controlrecord.DecodeStrict(fixturefiles.Read(t, bootstraprecord.Path(fixture.root)), &legacy); err == nil {
		t.Fatal("old strict reader accepted runtime-purpose record")
	}
	pair := bootstraprecord.PairRestartIntent{Predecessor: valid.Binding, Target: valid.Binding}
	if err := bootstraprecord.ValidatePairRestart(fixture.root, pair); err == nil {
		t.Fatal("same-binding runtime support weakened unequal-pair validation")
	}
	pair.Target.DaemonExecutable += "-next"
	writeRuntimeRestartFixtureRecord(t, fixture.root, bootstraprecord.Record{SchemaVersion: task.SchemaVersion, Restart: &pair})
	if record, found, err := bootstraprecord.Read(fixture.root); err != nil || !found || record.Restart == nil || record.RuntimeRestart != nil {
		t.Fatalf("legacy unequal pair stopped decoding: %+v, %t, %v", record, found, err)
	}
}

func runtimeRestartRecordFault(t *testing.T, root string, record restartrecord.Record, fault string) bootstraprecord.Record {
	t.Helper()
	bootstrap := bootstraprecord.Record{SchemaVersion: task.SchemaVersion, RuntimeRestart: &record}
	switch fault {
	case "both-purposes":
		bootstrap.Restart = &bootstraprecord.PairRestartIntent{Predecessor: record.Binding, Target: record.Binding}
	case "unknown-phase":
		record.Phase = "other"
	case "same-successor":
		record.Successor = record.From
	case "missing-ready-process":
		record.NewPID, record.NewProcessStart = 0, ""
	case "reused-incarnation":
		record.NewPID, record.NewProcessStart = record.OldPID, record.OldProcessStart
	case "foreign-binding":
		record.Binding.ConfigPath = filepath.Join(root, "other", "pueue.yml")
	default:
		t.Fatalf("unknown runtime record fault %q", fault)
	}
	return bootstrap
}

// Frozen from the released 0.10.0 runtime record at 24876d26. These types do
// not embed the candidate record: adding a field to it must not update this
// compatibility oracle or silently grant that field to the old strict reader.
type runtimeRestartV010Record struct {
	From            restartstate.RuntimeRestartReference `json:"from"`
	Binding         supervisorref.SupervisorRef          `json:"binding"`
	Phase           string                               `json:"phase"`
	OldPID          int                                  `json:"old_pid"`
	OldProcessStart string                               `json:"old_process_start"`
	Successor       restartstate.RuntimeRestartReference `json:"successor,omitempty"`
	NewPID          int                                  `json:"new_pid,omitempty"`
	NewProcessStart string                               `json:"new_process_start,omitempty"`
}

type runtimeRestartV010Bootstrap struct {
	SchemaVersion  int                       `json:"schema_version"`
	RuntimeRestart *runtimeRestartV010Record `json:"runtime_restart,omitempty"`
}

func TestRuntimeRestartVersion010RecordsRemainReadable(t *testing.T) {
	for _, test := range []struct {
		name, phase string
		successor   bool
		birth       bool
		birthToken  string
	}{
		{name: "requested", phase: "requested"},
		{name: "shutdown pending", phase: "shutdown_pending"},
		{name: "daemon closed", phase: "daemon_closed"},
		{name: "accepted unknown birth", phase: "successor_accepted", successor: true},
		{name: "accepted recorded birth", phase: "successor_accepted", successor: true, birth: true},
		{name: "ready", phase: "ready", successor: true, birth: true},
		{name: "long historical token", phase: "ready", successor: true, birth: true, birthToken: strings.Repeat("historical-token-", 8)},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture, from := runtimeRestartJournalFixture(t)
			legacy := runtimeRestartV010Record{From: from, Binding: fixture.client.Binding(), Phase: test.phase, OldPID: 101, OldProcessStart: "recorded-old"}
			if test.successor {
				legacy.Successor = runtimeRestartTestReference(t, fixture.root, 2)
			}
			if test.birth {
				legacy.NewPID, legacy.NewProcessStart = 102, "recorded-new"
				if test.birthToken != "" {
					legacy.NewProcessStart = test.birthToken
				}
			}
			assertRuntimeRestartV010Compatibility(t, fixture, legacy, test.birth)
		})
	}
}

func assertRuntimeRestartV010Compatibility(t *testing.T, fixture generationGuardFixture, legacy runtimeRestartV010Record, wantBirth bool) {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(runtimeRestartV010Bootstrap{SchemaVersion: 1, RuntimeRestart: &legacy})
	if err != nil {
		t.Fatal(err)
	}
	path := bootstraprecord.Path(fixture.root)
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	observed, err := restartview.Observe(t.Context(), fixture.root, legacy.From)
	want := restartstate.PrivateRuntimeRestartObservation{From: legacy.From, Binding: legacy.Binding, Phase: restartstate.RuntimeRestartPhase(legacy.Phase), Successor: legacy.Successor, SuccessorBirthRecorded: wantBirth}
	if err != nil || observed != want {
		t.Fatalf("released record changed meaning: %+v, %v", observed, err)
	}
	pending, err := restartview.Pending(t.Context(), fixture.root)
	if err != nil || pending != (legacy.Phase != "ready") || !bytes.Equal(data, fixturefiles.Read(t, path)) {
		t.Fatalf("released record observation mutated evidence or its fence: pending=%t err=%v", pending, err)
	}
	current, found, err := bootstraprecord.Read(fixture.root)
	if err != nil || !found || current.RuntimeRestart == nil {
		t.Fatalf("released record unavailable: found=%t err=%v", found, err)
	}
	if err = writeRuntimeRestartReplacement(fixture.root, *current.RuntimeRestart); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, fixturefiles.Read(t, path)) {
		t.Fatal("ordinary record acquired a new wire field on candidate rewrite")
	}
}

func runtimeRestartRetainedRecord(t *testing.T, fixture generationGuardFixture, from restartstate.RuntimeRestartReference) restartrecord.Record {
	t.Helper()
	record := runtimeRestartCompletedRecord(t, fixture, from)
	record.Successor = runtimeRestartTestReference(t, fixture.root, 3)
	record.NewPID, record.NewProcessStart = 103, "recorded-current"
	record.RetiredSuccessors = []restartrecord.Retirement{{Successor: runtimeRestartTestReference(t, fixture.root, 2), NewPID: 102, NewProcessStart: "recorded-retired"}}
	return record
}

func TestRuntimeRestartRetirementRejectsPreclosurePhases(t *testing.T) {
	for _, phase := range []restartstate.RuntimeRestartPhase{restartstate.RuntimeRestartRequested, restartstate.RuntimeRestartShutdownPending} {
		t.Run(string(phase), func(t *testing.T) {
			fixture, from := runtimeRestartJournalFixture(t)
			record := runtimeRestartRetainedRecord(t, fixture, from)
			record.Phase = restartstate.RuntimeRestartDaemonClosed
			record.Successor, record.NewPID, record.NewProcessStart = "", 0, ""
			if err := writeRuntimeRestartReplacement(fixture.root, record); err != nil {
				t.Fatal(err)
			}
			before := fixturefiles.Read(t, bootstraprecord.Path(fixture.root))
			invalid := record
			invalid.Phase = phase
			commits := 0
			fixture.client.options.PrivateGenerationGuard = generationGuardFunc(func(_ context.Context, _ string, commit func() error) error {
				commits++
				return commit()
			})
			err := WithExistingBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
				return fixture.client.replaceRuntimeRestartRecord(ctx, fixture.root, record, invalid)
			})
			if !errors.Is(err, protocol.ErrBinding) || commits != 0 {
				t.Errorf("impossible retirement phase reached publication: commits=%d err=%v", commits, err)
			}
			if !bytes.Equal(before, fixturefiles.Read(t, bootstraprecord.Path(fixture.root))) {
				t.Error("refused preclosure publication changed the retained witness")
			}
			// Write malformed record DATA through the fixture, bypassing the
			// producer, to exercise strict readers independently of its refusal.
			writeRuntimeRestartFixtureRecord(t, fixture.root, bootstraprecord.Record{SchemaVersion: task.SchemaVersion, RuntimeRestart: &invalid})
			assertRuntimeRestartPreclosureReadRefused(t, fixture, from)
		})
	}
}

func assertRuntimeRestartPreclosureReadRefused(t *testing.T, fixture generationGuardFixture, from restartstate.RuntimeRestartReference) {
	t.Helper()
	before := fixturefiles.Read(t, bootstraprecord.Path(fixture.root))
	if _, found, err := bootstraprecord.Read(fixture.root); !errors.Is(err, protocol.ErrBinding) || found {
		t.Errorf("strict reader accepted impossible retirement history: found=%t err=%v", found, err)
	}
	if observed, err := restartview.Observe(t.Context(), fixture.root, from); !errors.Is(err, protocol.ErrBinding) || observed != (restartstate.PrivateRuntimeRestartObservation{}) {
		t.Errorf("corrupt history granted a public restart projection: zero=%t err=%v", observed == (restartstate.PrivateRuntimeRestartObservation{}), err)
	}
	if pending, err := restartview.Pending(t.Context(), fixture.root); !errors.Is(err, protocol.ErrBinding) || pending {
		t.Errorf("corrupt history became an ordinary pending state: pending=%t err=%v", pending, err)
	}
	if !bytes.Equal(before, fixturefiles.Read(t, bootstraprecord.Path(fixture.root))) {
		t.Fatal("refused reads changed the malformed journal evidence")
	}
}

func TestRuntimeRestartVersion010ReaderRefusesRetirementReceipts(t *testing.T) {
	for _, phase := range []restartstate.RuntimeRestartPhase{restartstate.RuntimeRestartDaemonClosed, restartstate.RuntimeRestartSuccessorAccepted, restartstate.RuntimeRestartReady} {
		t.Run(string(phase), func(t *testing.T) {
			fixture, from := runtimeRestartJournalFixture(t)
			record := runtimeRestartRetainedRecord(t, fixture, from)
			record.Phase = phase
			if phase == restartstate.RuntimeRestartDaemonClosed {
				record.Successor, record.NewPID, record.NewProcessStart = "", 0, ""
			}
			if err := restartrecord.Validate(fixture.root, record); err != nil {
				t.Fatal(err)
			}
			if err := writeRuntimeRestartReplacement(fixture.root, record); err != nil {
				t.Fatal(err)
			}
			data := fixturefiles.Read(t, bootstraprecord.Path(fixture.root))
			var legacy runtimeRestartV010Bootstrap
			if err := controlrecord.DecodeStrict(data, &legacy); err == nil || !strings.Contains(err.Error(), "retired_successors") {
				t.Fatalf("released strict shape accepted or misclassified retirement evidence: %v", err)
			}
			current, found, err := bootstraprecord.Read(fixture.root)
			if err != nil || !found || current.RuntimeRestart == nil || !reflect.DeepEqual(*current.RuntimeRestart, record) {
				t.Fatalf("candidate lost its retained receipt: %+v, found=%t err=%v", current, found, err)
			}
		})
	}
}

func TestRuntimeRestartRetirementReceiptUsesExistingSupersessionBoundary(t *testing.T) {
	fixture, from := runtimeRestartJournalFixture(t)
	record := runtimeRestartRetainedRecord(t, fixture, from)
	if err := writeRuntimeRestartReplacement(fixture.root, record); err != nil {
		t.Fatal(err)
	}
	before := fixturefiles.Read(t, bootstraprecord.Path(fixture.root))
	if err := clearPrivateBootstrapPending(fixture.root); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, fixturefiles.Read(t, bootstraprecord.Path(fixture.root))) {
		t.Fatal("generic clear discarded the completed retirement witness")
	}
	next := record.Successor
	fixture.client.options.PrivateRuntimeRestartAuthorizer = func(_ context.Context, _ string, got restartstate.RuntimeRestartReference, _ supervisorref.SupervisorRef, _ []queuestatus.Job) error {
		if got != next {
			return restartstate.ErrPrivateRuntimeRestartAuthorization
		}
		return nil
	}
	acceptRuntimeRestartTest(t, fixture, next)
	if _, err := restartview.Observe(t.Context(), fixture.root, from); !errors.Is(err, restartstate.ErrPrivateRuntimeRestartReferenceNotRetained) {
		t.Fatalf("supported supersession retained an obsolete operation: %v", err)
	}
	data := fixturefiles.Read(t, bootstraprecord.Path(fixture.root))
	var legacy runtimeRestartV010Bootstrap
	if err := controlrecord.DecodeStrict(data, &legacy); err != nil || legacy.RuntimeRestart == nil || legacy.RuntimeRestart.From != next {
		t.Fatalf("ordinary supported supersession remained new-format-only: %v", err)
	}
}

func TestRuntimeRestartRetirementRejectsDarwinIncarnationAliases(t *testing.T) {
	fixture, from := runtimeRestartJournalFixture(t)
	for _, test := range []struct {
		name string
		edit func(*restartrecord.Record)
	}{
		{name: "original daemon", edit: func(record *restartrecord.Record) { record.OldPID, record.OldProcessStart = 102, "darwin:12:34" }},
		{name: "active daemon", edit: func(record *restartrecord.Record) { record.NewPID, record.NewProcessStart = 102, "darwin:12:34" }},
		{name: "earlier retirement", edit: func(record *restartrecord.Record) {
			record.RetiredSuccessors = append(record.RetiredSuccessors, restartrecord.Retirement{Successor: runtimeRestartTestReference(t, fixture.root, 4), NewPID: 102, NewProcessStart: "darwin:12:34"})
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			record := runtimeRestartRetainedRecord(t, fixture, from)
			record.RetiredSuccessors[0].NewProcessStart = "darwin-v2:12:34:99"
			test.edit(&record)
			if err := restartrecord.Validate(fixture.root, record); !errors.Is(err, protocol.ErrBinding) {
				t.Fatalf("retirement reused a canonically identical daemon incarnation: %v", err)
			}
		})
	}
	old, err := processidentity.NewProcessRef(102, "darwin:12:34")
	if err != nil {
		t.Fatal(err)
	}
	next, err := processidentity.NewProcessRef(102, "darwin-v2:12:35:99")
	if err != nil {
		t.Fatal(err)
	}
	if same, err := processidentity.SameProcess(old, next); err != nil || same {
		t.Fatalf("distinct Darwin births were collapsed by fixture assumptions: same=%t err=%v", same, err)
	}
}

func TestRuntimeRestartRetirementWriterPreservesReadableRecordOnSizeRefusal(t *testing.T) {
	fixture, from := runtimeRestartJournalFixture(t)
	record := runtimeRestartRetainedRecord(t, fixture, from)
	if err := writeRuntimeRestartReplacement(fixture.root, record); err != nil {
		t.Fatal(err)
	}
	before := fixturefiles.Read(t, bootstraprecord.Path(fixture.root))
	oversized := record
	oversized.OldProcessStart += strings.Repeat("x", protocol.MaxControlBytes-len(before)+1)
	err := writeRuntimeRestartReplacement(fixture.root, oversized)
	if !errors.Is(err, protocol.ErrBinding) || !errors.Is(err, protocol.ErrControlLimit) || errors.Is(err, restartstate.ErrPrivateRuntimeRestartPending) {
		t.Fatalf("oversized record publication was not a hard refusal: %v", err)
	}
	if !bytes.Equal(before, fixturefiles.Read(t, bootstraprecord.Path(fixture.root))) {
		t.Fatal("oversized publication destroyed the previously readable receipt")
	}
	if _, found, readErr := bootstraprecord.Read(fixture.root); readErr != nil || !found {
		t.Fatalf("size refusal left an unreadable journal: found=%t err=%v", found, readErr)
	}
}
