package routefixture

import (
	"strings"
	"testing"
	"time"

	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	fixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func RoutedMetadataSource(t *testing.T, fixture controlfixture.ParentMigrationFixture, saved supervisorref.SupervisorRef) infrabinding.SavedBindingSource {
	t.Helper()
	return RoutedMetadataSourceForTask(t, fixture, saved, strings.Repeat("a", 32))
}

func RoutedMetadataSourceForTask(t *testing.T, fixture controlfixture.ParentMigrationFixture, saved supervisorref.SupervisorRef, taskID string) infrabinding.SavedBindingSource {
	t.Helper()
	request := fixtureinspection.NewInspectionRequest(t, fixture.Store)
	request.TaskID = taskID
	digest := taskdigest.ComputeSHA256([]byte("continuation routing fixture"))
	meta := taskmeta.MetaRecord{
		SchemaVersion: task.SchemaVersion, RootID: request.RootID, TaskID: request.TaskID,
		RequestedConfig: request.RequestedConfig, EffectiveConfig: effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: digest},
		Containment: "fixture-only", Approval: "never", ProviderExecutable: saved.ClientExecutable, ProviderVersion: "fixture-v2",
		PublisherBuild: "routing-fixture", PublisherVersion: "routing-fixture", Predicate: predicateref.FixturePredicateRef(),
		SupervisorConfig: saved, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	td, err := fixture.Store.CreateTask(request.TaskID, &request, []byte("inspection brief"), &meta)
	if err != nil {
		t.Fatal(err)
	}
	if err = td.Close(); err != nil {
		t.Fatal(err)
	}
	source, err := supervisorbinding.NewSavedBindingSource(request.RootID, infrabinding.SavedBindingTaskMetadata, request.TaskID, "", saved)
	if err != nil {
		t.Fatal(err)
	}
	return source
}
