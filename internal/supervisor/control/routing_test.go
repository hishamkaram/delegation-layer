package control_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	queueconfig "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/config"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	supervisorconfig "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/generationfixture"
	supervisorroutefixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/routefixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	supervisorretry "github.com/hishamkaram/delegation-layer/internal/supervisor/retry"
	fixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// These fixtures exercise public control decisions and durable target effects.
// Their finite command scripts confer no native resident or daemon authority.
func TestControlRuntimeSavedReplyRequiresFreshReadyProof(t *testing.T) {
	for _, contactError := range []bool{false, true} {
		t.Run(map[bool]string{false: "unready reply", true: "unknown contact"}[contactError], func(t *testing.T) {
			exerciseSavedControlReply(t, contactError)
		})
	}
}

func exerciseSavedControlReply(t *testing.T, contactError bool) {
	t.Helper()
	fixture := controlfixture.NewSavedControlFixture(t)
	source, err := supervisorbinding.NewSavedBindingSource(fixture.Store.RootID, infrabinding.SavedBindingTaskSubmission, strings.Repeat("a", 32), "", fixture.Target)
	if err != nil {
		t.Fatal(err)
	}
	unknown := errors.New("unknown routed outcome")
	calls := 0
	routing := controlfixture.SelectedControlRouting{Saved: func(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext, observed infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
		calls++
		if store != fixture.Store || observed != source || selected.Root != fixture.Store.Root || selected.RootID != fixture.Store.RootID {
			t.Fatal("saved routing changed canonical target or subject")
		}
		if _, finite := ctx.Deadline(); !finite {
			t.Fatal("saved routing lost finite control context")
		}
		if contactError {
			return infradisposition.Disposition{}, unknown
		}
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}}
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Lookup: installation.ExecutableLookup{InitialExecutable: fixture.Target.ClientExecutable}, Routing: routing}).RecoverSaved(t.Context(), fixture.Store, fixture.Target, source)
	if client != nil {
		t.Fatal(errors.Join(errors.New("unready reply produced a client"), client.CloseAfterPending(err)))
	}
	want := supervisorcontrol.ErrInfrastructureAuthorityUnavailable
	if contactError {
		want = unknown
	}
	if !errors.Is(err, want) || calls != 1 {
		t.Fatalf("saved reply replaced proof or retried contact: calls=%d err=%v", calls, err)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("saved cold observation/contact entered local recovery")
	}
}

func TestControlRuntimeSavedTaskObservationReadyAliasAvoidsOwner(t *testing.T) {
	fixture, source, runtimeBinding := newRoutedTaskObservationAliasFixture(t)
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	calls := 0
	routing := controlfixture.SelectedControlRouting{Saved: func(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
		calls++
		return infradisposition.Disposition{}, errors.New("ready task alias must not contact owner")
	}}
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Routing: routing}).RecoverSavedTaskObservation(t.Context(), fixture.Store, fixture.Target, source)
	requireCompatibleControlClient(t, client, err, fixture.Target, runtimeBinding)
	if calls != 0 {
		t.Fatalf("ready task alias contacted owner %d times", calls)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("ready task observation changed durable alias or migration records")
	}
	assertGeneralSavedRecoveryRefusesTaskAlias(t, fixture, source)
}

func TestControlRuntimeSavedTaskObservationReprobesAliasAfterOwner(t *testing.T) {
	fixture, source, runtimeBinding := newRoutedTaskObservationAliasFixture(t)
	dataDirectory := filepath.Join(filepath.Dir(fixture.Target.ConfigPath), "data")
	if err := os.Remove(dataDirectory); err != nil {
		t.Fatal(err)
	}
	pin, err := fixture.Store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	var afterOwner map[string]controlfixture.ParentMigrationTreeEntry
	routing := controlfixture.SelectedControlRouting{Saved: func(ctx context.Context, actual *taskdir.Store, selected infralaunch.LaunchContext, observed infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
		calls++
		if actual != fixture.Store || observed != source || selected.Root != pin.Root() || selected.RootID != pin.RootID() {
			t.Fatal("task alias recovery changed its borrowed store or saved subject")
		}
		borrowed, pinErr := actual.PinRootContext(ctx)
		if pinErr != nil || !borrowed.Equal(pin) {
			t.Fatalf("owner contact lost the caller's live root pin: %v", pinErr)
		}
		saved, readErr := supervisorcontrol.ReadTaskMetadataSupervisor(ctx, actual, observed)
		if readErr != nil || saved != fixture.Target {
			t.Fatalf("owner contact could not read the original task binding: %v", readErr)
		}
		if mkdirErr := os.Mkdir(dataDirectory, 0o700); mkdirErr != nil {
			t.Fatal(mkdirErr)
		}
		afterOwner = controlfixture.ParentMigrationTree(t, fixture.Store.Root)
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}}
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Lookup: installation.ExecutableLookup{InitialExecutable: fixture.Target.ClientExecutable}, Routing: routing}).RecoverSavedTaskObservation(t.Context(), fixture.Store, fixture.Target, source)
	requireCompatibleControlClient(t, client, err, fixture.Target, runtimeBinding)
	if calls != 1 {
		t.Fatalf("task alias recovery contacted owner %d times, want one", calls)
	}
	if !maps.Equal(afterOwner, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("second task probe changed the owner's recovered state")
	}
	assertGeneralSavedRecoveryRefusesTaskAlias(t, fixture, source)
}

// Reuse the canonical store and finite command fixture. These prepared records
// model an owner reply; the no-start/no-wait guards confer no daemon authority.
func newRoutedTaskObservationAliasFixture(t *testing.T) (controlfixture.ParentMigrationFixture, infrabinding.SavedBindingSource, supervisorref.SupervisorRef) {
	t.Helper()
	fixture, _ := supervisorroutefixture.NewWarmContinuationFixture(t)
	source := supervisorroutefixture.RoutedMetadataSourceForTask(t, fixture, fixture.Target, strings.Repeat("b", 32))
	config, err := os.ReadFile(fixture.Target.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	savedConfig, err := queueconfig.ParseConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	var document controlfixture.SavedRoutingFixtureConfig
	if err = json.Unmarshal(config, &document); err != nil {
		t.Fatal(err)
	}
	// Re-encode the authored fixture schema with whitespace only; its effective
	// config stays identical while the alias's own raw digest changes.
	alias, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	alias = append(alias, '\n')
	aliasConfig, err := queueconfig.ParseConfig(alias)
	if err != nil || !reflect.DeepEqual(savedConfig, aliasConfig) {
		t.Fatalf("fixture reserialization changed the parsed native config: %v", err)
	}
	base := filepath.Dir(fixture.Target.ConfigPath)
	aliasPath := filepath.Join(base, "legacy-pueue.yml")
	if err = os.WriteFile(aliasPath, alias, 0o600); err != nil {
		t.Fatal(err)
	}
	aliasDigest := taskdigest.ComputeSHA256(alias)
	if aliasDigest == fixture.Target.ConfigDigest {
		t.Fatal("equivalent alias did not change the original raw config")
	}
	controlfixture.WriteContinuationFixtureRecord(t, filepath.Join(base, "legacy-supervisor.json"), struct {
		SchemaVersion int                         `json:"schema_version"`
		Supervisor    supervisorref.SupervisorRef `json:"supervisor"`
		ConfigPath    string                      `json:"config_path"`
		ConfigSHA256  string                      `json:"config_sha256"`
	}{task.SchemaVersion, fixture.Target, aliasPath, aliasDigest})
	document.Shared.UnixSocketPath = filepath.Join(base, "next.sock")
	changed, err := controlrecord.MarshalCanonical(document)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(fixture.Target.ConfigPath, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	successor := controlfixture.ParentMigrationPair(t, fixture, "task-observation-successor")
	controlfixture.WriteContinuationFixtureRecord(t, filepath.Join(base, "migration.json"), controlfixture.ParentMigrationRecordFixture{
		SchemaVersion: task.SchemaVersion, Legacy: controlfixture.ParentMigrationIdentity(fixture.Target), Successor: controlfixture.ParentMigrationIdentity(successor),
	})
	if pending, pendingErr := generationhistory.Pending(fixture.Store.Root); pendingErr != nil || !pending {
		t.Fatalf("task alias fixture lacks a valid prepared migration: pending=%t err=%v", pending, pendingErr)
	}
	runtimeBinding := fixture.Target
	runtimeBinding.ConfigPath, runtimeBinding.ConfigDigest = aliasPath, aliasDigest
	return fixture, source, runtimeBinding
}

func assertGeneralSavedRecoveryRefusesTaskAlias(t *testing.T, fixture controlfixture.ParentMigrationFixture, source infrabinding.SavedBindingSource) {
	t.Helper()
	for _, open := range []bool{false, true} {
		refused := errors.New("general recovery requires owner preparation")
		calls := 0
		runtime := supervisorcontrol.ControlRuntime{Options: fixture.Options, Lookup: installation.ExecutableLookup{InitialExecutable: fixture.Target.ClientExecutable}, Routing: controlfixture.SelectedControlRouting{Saved: func(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
			calls++
			return infradisposition.Disposition{}, refused
		}}, OpenStore: func(ctx context.Context, root string) (*taskdir.Store, error) {
			return taskdir.OpenStoreWithPredicatesContext(ctx, root, predicate.Default())
		}}
		before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
		var client *pueue.Client
		var err error
		if open {
			client, err = runtime.OpenSaved(t.Context(), fixture.Store.Root, fixture.Target, source)
		} else {
			client, err = runtime.RecoverSaved(t.Context(), fixture.Store, fixture.Target, source)
		}
		if client != nil {
			t.Fatal(privateadmission.ClosePrivateAdmissionTransition(client, errors.New("general recovery accepted a task-only alias")))
		}
		if !errors.Is(err, refused) || calls != 1 {
			t.Fatalf("general recovery broadened task alias readiness: open=%t calls=%d err=%v", open, calls, err)
		}
		after := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
		if open && before[".probe"].Mode.IsDir() && after[".probe"].Mode.IsDir() {
			// Opening Store probes filesystem support by creating and removing a
			// child of .probe. Only that existing directory's mtime may change.
			probe := after[".probe"]
			probe.Modified = before[".probe"].Modified
			after[".probe"] = probe
		}
		if !maps.Equal(before, after) {
			logSavedControlTreeChanges(t, before, after)
			t.Fatalf("general recovery mutated a prepared task alias: open=%t", open)
		}
	}
}

func logSavedControlTreeChanges(t *testing.T, before, after map[string]controlfixture.ParentMigrationTreeEntry) {
	t.Helper()
	paths := make(map[string]struct{}, len(before)+len(after))
	for path := range before {
		paths[path] = struct{}{}
	}
	for path := range after {
		paths[path] = struct{}{}
	}
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		previous, wasPresent := before[path]
		current, isPresent := after[path]
		if wasPresent == isPresent && previous == current {
			continue
		}
		t.Logf("path=%q present=%t→%t mode=%v→%v modified=%s→%s content_changed=%t", path,
			wasPresent, isPresent, previous.Mode, current.Mode, previous.Modified.Format(time.RFC3339Nano),
			current.Modified.Format(time.RFC3339Nano), previous.Content != current.Content)
	}
}

func TestControlRuntimeManualPreservesReportAndSelectedContext(t *testing.T) {
	store := generationfixture.NewGenerationStore(t)
	report := infrapreparation.ManualMigrationReport{State: infrapreparation.ManualMigrationNotInitialized, Legacy: infrapreparation.ManualMigrationLegacyNotPresent, Active: infrapreparation.ManualMigrationActiveNone}
	calls := 0
	routing := controlfixture.SelectedControlRouting{Manual: func(ctx context.Context, actual *taskdir.Store, selected infralaunch.LaunchContext) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, error) {
		calls++
		if actual != store || selected.Root != store.Root || selected.RootID != store.RootID {
			t.Fatal("manual routing replaced actual target")
		}
		origin, found, err := infraorigin.ReadOrigin(selected.ControlEnvironment)
		if err != nil || !found || origin.RootID() != store.RootID {
			t.Fatal("manual routing lost selected target overlay")
		}
		if _, finite := ctx.Deadline(); !finite {
			t.Fatal("manual routing lost finite deadline")
		}
		return infradisposition.Disposition{}, report, nil
	}}
	before := taskfixture.ObservationTree(t, store.Root)
	disposition, observed, err := (supervisorcontrol.ControlRuntime{Lookup: controlRoutingLookup(t), Routing: routing}).MigrateOwn(t.Context(), store)
	if err != nil || disposition != (infradisposition.Disposition{}) || observed != report || calls != 1 {
		t.Fatalf("valid not-initialized race lost report: calls=%d err=%v", calls, err)
	}
	if !slices.Equal(before, taskfixture.ObservationTree(t, store.Root)) {
		t.Fatal("manual routing performed local initialization")
	}
}

type routedStoreRetentionError struct {
	Store *taskdir.Store
	cause error
}

func (e *routedStoreRetentionError) Error() string                 { return e.cause.Error() }
func (e *routedStoreRetentionError) Unwrap() error                 { return e.cause }
func (e *routedStoreRetentionError) RetainedStore() *taskdir.Store { return e.Store }

func TestControlRuntimeOpenSavedRetainsCleanupStore(t *testing.T) {
	fixture := controlfixture.NewSavedControlFixture(t)
	source, err := supervisorbinding.NewSavedBindingSource(fixture.Store.RootID, infrabinding.SavedBindingTaskMetadata, strings.Repeat("a", 32), "", fixture.Target)
	if err != nil {
		t.Fatal(err)
	}
	retained := &routedStoreRetentionError{Store: fixture.Store, cause: errors.New("owned startup cleanup unresolved")}
	runtime := supervisorcontrol.ControlRuntime{Options: fixture.Options, Lookup: installation.ExecutableLookup{InitialExecutable: fixture.Target.ClientExecutable}, OpenStore: func(context.Context, string) (*taskdir.Store, error) { return fixture.Store, nil }, Routing: controlfixture.SelectedControlRouting{Saved: func(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
		return infradisposition.Disposition{}, retained
	}}}
	client, err := runtime.OpenSaved(t.Context(), fixture.Store.Root, fixture.Target, source)
	if client != nil || !errors.Is(err, retained) || !taskdir.CleanupRetainsStore(err, fixture.Store) {
		t.Fatalf("routed cleanup owner lost: %v", err)
	}
	if _, pinErr := fixture.Store.PinRootContext(t.Context()); pinErr != nil {
		t.Fatalf("routed cleanup prematurely closed borrowed store: %v", pinErr)
	}
	retained.Store = nil
	if taskdir.CleanupRetainsStore(err, fixture.Store) {
		t.Fatal("settled cleanup still retains store")
	}
}

func TestSubmittedQueueRepairRoutesCommittedSubmission(t *testing.T) {
	fixture := controlfixture.NewSavedControlFixture(t)
	request := fixtureinspection.NewInspectionRequest(t, fixture.Store)
	digest := taskdigest.ComputeSHA256([]byte("routing fixture"))
	meta := taskmeta.MetaRecord{
		SchemaVersion: task.SchemaVersion, RootID: request.RootID, TaskID: request.TaskID,
		RequestedConfig: request.RequestedConfig, EffectiveConfig: effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: digest},
		Containment: "fixture-only", Approval: "never", ProviderExecutable: fixture.Target.ClientExecutable, ProviderVersion: "fixture-v2",
		PublisherBuild: "routing-fixture", PublisherVersion: "routing-fixture", Predicate: predicateref.FixturePredicateRef(),
		SupervisorConfig: fixture.Target, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	td, err := fixture.Store.CreateTask(request.TaskID, &request, []byte("inspection brief"), &meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	submission := controlfixture.CommitRoutedTaskSubmission(t, td, fixture.Target)
	refused := errors.New("fixture refuses after submitted-source selection")
	calls := 0
	routing := controlfixture.SelectedControlRouting{Saved: func(_ context.Context, store *taskdir.Store, _ infralaunch.LaunchContext, source infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
		calls++
		if store != fixture.Store || source.Kind != infrabinding.SavedBindingTaskSubmission || source.OwnerID != submission.TaskID || source.RootID != submission.RootID {
			t.Fatal("submitted queue repair selected a preparation slot")
		}
		if sourceErr := source.ValidateBinding(submission.Supervisor); sourceErr != nil {
			t.Fatal(sourceErr)
		}
		return infradisposition.Disposition{}, refused
	}}
	err = supervisorretry.RepairQueueForSubmittedTask(t.Context(), fixture.Store, submission, &meta, supervisorconfig.AdmissionOptions{Control: fixture.Options, InitialExecutable: fixture.Target.ClientExecutable, Routing: routing})
	if !errors.Is(err, refused) || calls != 1 {
		t.Fatalf("submitted queue repair bypassed exact recovery source: calls=%d err=%v", calls, err)
	}
}
