package control_test

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/generationfixture"
	supervisorroutefixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/routefixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestReadTaskMetadataSupervisorRejectsChangedSubjectWithoutWrites(t *testing.T) {
	fixture := controlfixture.NewSavedControlFixture(t)
	source := supervisorroutefixture.RoutedMetadataSource(t, fixture, fixture.Target)
	for _, name := range []string{"kind", "root", "digest", "owner", "canceled"} {
		t.Run(name, func(t *testing.T) {
			altered, ctx := source, t.Context()
			var want error = infraorigin.ErrIdentity
			switch name {
			case "kind":
				altered.Kind = infrabinding.SavedBindingTaskSubmission
			case "root":
				altered.RootID = strings.Repeat("b", 32)
			case "digest":
				altered.BindingSHA256 = taskdigest.ComputeSHA256([]byte("forged metadata binding"))
			case "owner":
				altered.OwnerID = strings.Repeat("c", 32)
				want = os.ErrNotExist
			case "canceled":
				canceled, cancel := context.WithCancel(ctx)
				cancel()
				ctx, want = canceled, context.Canceled
			}
			before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
			_, err := supervisorcontrol.ReadTaskMetadataSupervisor(ctx, fixture.Store, altered)
			if !errors.Is(err, want) {
				t.Fatalf("changed metadata source accepted: %v", err)
			}
			if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
				t.Fatal("validating metadata read changed target")
			}
		})
	}
}

func TestControlContinuationWarmMappedGenerationNeedsNoRoute(t *testing.T) {
	fixture, source := supervisorroutefixture.NewWarmContinuationFixture(t)
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options}).PrepareContinuation(t.Context(), fixture.Store, source)
	if client != nil {
		defer func() {
			if closeErr := client.CloseAfterPending(err); closeErr != nil {
				t.Error(closeErr)
			}
		}()
	}
	if err != nil || client == nil {
		t.Fatalf("warm mapped continuation required owner contact: %v", err)
	}
	if client.Binding() != fixture.Target || client.RuntimeBinding() != fixture.Target {
		t.Fatal("continuation returned original metadata instead of verified active binding")
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("warm continuation changed durable state")
	}
}

func TestControlContinuationColdUsesOriginalMetadataAndNoFallback(t *testing.T) {
	fixture, source := supervisorroutefixture.NewWarmContinuationFixture(t)
	fixture.Options.Environment = append(fixture.Options.Environment, "CONTROL_FIXTURE_UNAVAILABLE=1")
	unknown := errors.New("continuation outcome unknown")
	calls := 0
	routing := controlfixture.SelectedControlRouting{Continuation: func(_ context.Context, actual *taskdir.Store, _ infralaunch.LaunchContext, observed infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
		calls++
		if actual != fixture.Store || observed != source || observed.ValidateBinding(fixture.Legacy) != nil || observed.ValidateBinding(fixture.Target) == nil {
			t.Fatal("derived generation replaced original metadata source")
		}
		return infradisposition.Disposition{}, unknown
	}}
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Routing: routing}).PrepareContinuation(t.Context(), fixture.Store, source)
	if client != nil {
		t.Fatal(privateadmission.ClosePrivateAdmissionTransition(client, errors.New("unknown outcome returned ready client")))
	}
	if !errors.Is(err, unknown) || calls != 1 {
		t.Fatalf("cold continuation changed intent or retried: calls=%d err=%v", calls, err)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("cold continuation performed local preparation")
	}
}

func TestControlContinuationGroupCleanupRequiresExplicitRoute(t *testing.T) {
	fixture, source := supervisorroutefixture.NewWarmContinuationFixture(t)
	generationfixture.WriteGenerationGroup(t, fixture.Store, supervisorgeneration.InspectionGroup(fixture.Store.RootID, fixture.Legacy))
	refused := errors.New("fixture refuses continuation cleanup")
	calls := 0
	routing := controlfixture.SelectedControlRouting{Continuation: func(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
		calls++
		return infradisposition.Disposition{}, refused
	}}
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Routing: routing}).PrepareContinuation(t.Context(), fixture.Store, source)
	if client != nil {
		t.Fatal(privateadmission.ClosePrivateAdmissionTransition(client, errors.New("pending cleanup skipped owner")))
	}
	if !errors.Is(err, refused) || calls != 1 {
		t.Fatalf("pending cleanup used ordinary Saved recovery: calls=%d err=%v", calls, err)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("ordinary caller changed pending cleanup")
	}
}

func TestControlContinuationDifferentAliasPreservesCanonicalRefusal(t *testing.T) {
	fixture, source := supervisorroutefixture.NewWarmContinuationFixture(t)
	controlfixture.WriteContinuationAlias(t, fixture, fixture.Legacy)
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options}).PrepareContinuation(t.Context(), fixture.Store, source)
	if client != nil {
		t.Fatal(privateadmission.ClosePrivateAdmissionTransition(client, errors.New("unresolved generation returned ready client")))
	}
	if !errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("unresolved generation lost canonical refusal: %v", err)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("unresolved generation changed durable state")
	}
}

func TestControlContinuationSameActiveAliasRemainsPassive(t *testing.T) {
	fixture, _ := supervisorroutefixture.NewWarmContinuationFixture(t)
	// Same-identity recovery data needs no retirement. Original metadata still
	// names A, so use B's immutable metadata to exercise this warm alias row.
	source := supervisorroutefixture.RoutedMetadataSourceForTask(t, fixture, fixture.Target, strings.Repeat("b", 32))
	controlfixture.WriteContinuationAlias(t, fixture, fixture.Target)
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options}).PrepareContinuation(t.Context(), fixture.Store, source)
	if client != nil {
		defer func() {
			if closeErr := client.CloseAfterPending(err); closeErr != nil {
				t.Error(closeErr)
			}
		}()
	}
	if err != nil || client == nil || client.Binding() != fixture.Target {
		t.Fatalf("same-identity active alias required owner: %v", err)
	}
	if client.RuntimeBinding().ConfigPath != client.Binding().ConfigPath {
		t.Fatal("continuation producer returned a non-admission alias transport")
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("same-identity alias entered cleanup")
	}
}

func TestControlContinuationReadsActualThirdGenerationAfterRoute(t *testing.T) {
	fixture, source := supervisorroutefixture.NewWarmContinuationFixture(t)
	second := fixture.Target
	third := controlfixture.ParentMigrationPair(t, fixture, "third-generation")
	dataDirectory := filepath.Join(filepath.Dir(second.ConfigPath), "data")
	if err := os.Remove(dataDirectory); err != nil {
		t.Fatal(err)
	}
	calls := 0
	routing := controlfixture.SelectedControlRouting{Continuation: func(_ context.Context, actual *taskdir.Store, _ infralaunch.LaunchContext, observed infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
		calls++
		if actual != fixture.Store || observed != source {
			t.Fatal("continuation route lost original record slot")
		}
		// Simulate the resident's completed durable result. No native Start or
		// generation API is bypassed by the production consumer under test.
		if err := os.Mkdir(dataDirectory, 0o700); err != nil {
			t.Fatal(err)
		}
		advanced := fixture
		advanced.Target = third
		controlfixture.WriteContinuationGeneration(t, advanced, []controlfixture.ParentMigrationRecordFixture{
			{SchemaVersion: task.SchemaVersion, Legacy: controlfixture.ParentMigrationIdentity(fixture.Legacy), Successor: controlfixture.ParentMigrationIdentity(second), LegacyPID: 12345, LegacyStopped: true},
			{SchemaVersion: task.SchemaVersion, Legacy: controlfixture.ParentMigrationIdentity(second), Successor: controlfixture.ParentMigrationIdentity(third), LegacyPID: 12346, LegacyStopped: true},
		})
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}}
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Routing: routing}).PrepareContinuation(t.Context(), fixture.Store, source)
	if client != nil {
		defer func() {
			if closeErr := client.CloseAfterPending(err); closeErr != nil {
				t.Error(closeErr)
			}
		}()
	}
	if err != nil || client == nil || calls != 1 {
		t.Fatalf("third generation failed passive readback: calls=%d err=%v", calls, err)
	}
	if client.Binding() != third || client.RuntimeBinding() != third {
		t.Fatal("continuation returned stale predecessor or prepared candidate")
	}
	original, readErr := supervisorcontrol.ReadTaskMetadataSupervisor(t.Context(), fixture.Store, source)
	if readErr != nil || original != fixture.Legacy {
		t.Fatal("continuation rewrote immutable predecessor metadata")
	}
}
