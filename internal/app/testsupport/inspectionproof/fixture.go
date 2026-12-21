package inspectionproof

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/inspectioncandidate"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Fixture struct {
	Store         *taskdir.Store
	operation     *inspectionop.Operation
	Request       taskspec.TaskRecord
	Meta          metarecord.MetaRecord
	candidate     providercandidate.ProfileCandidate
	workerPath    string
	finalizeCalls int
	projectCalls  int
}

func New(t *testing.T, workerSuccess bool) *Fixture {
	return WithOwnership(t, workerSuccess, metarecord.RunnerOwnershipCustom)
}

func WithOwnership(t *testing.T, workerSuccess bool, runnerOwnership string) *Fixture {
	t.Helper()
	store, request, workspace, base := newRequest(t)
	fixture := &Fixture{Store: store, Request: request}
	workerPath, workerSHA, snapshot, definitionSHA := newDefinition(t, fixture, base, workspace, filepath.Join(base, "inspection-worker"))
	fixture.workerPath = workerPath
	configure(t, fixture, request, workspace, base, runnerOwnership, workerSHA, snapshot, definitionSHA)
	recordResults(t, fixture, workerSuccess)
	return fixture
}

func newRequest(t *testing.T) (*taskdir.Store, taskspec.TaskRecord, string, string) {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	request := taskspec.TaskRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        store.RootID,
		TaskID:        strings.Repeat("7", 32),
		Provider:      "fixture:test",
		Mode:          "read-only",
		CanonicalCwd:  workspace,
		RequestedConfig: taskrequest.TaskConfig{
			Permission: "read-only",
			Budget:     "1m0s",
		},
		BudgetNanos: int64(time.Minute),
		BriefSHA256: taskdigest.ComputeSHA256([]byte("inspection brief")),
		BriefLength: int64(len("inspection brief")),
	}
	rawBase := supervisorfixturepaths.CanonicalTempDir(t)
	base, err := filepath.EvalSymlinks(rawBase)
	if err != nil {
		t.Fatal(err)
	}
	return store, request, workspace, base
}

func newDefinition(
	t *testing.T,
	fixture *Fixture,
	base, workspace, workerPath string,
) (string, string, providerinspection.InspectionDefinition, string) {
	t.Helper()
	helperPath := filepath.Join(base, "inspection-helper")
	WriteExecutable(t, helperPath, []byte("helper bytes"))
	WriteExecutable(t, workerPath, []byte("worker bytes"))
	workerSHA := strings.Repeat("b", 64) // historical executable identity DATA
	definition := providerinspection.InspectionDefinition{
		Revision:         "fixture-inspection-v1",
		Executable:       helperPath,
		ExecutableSHA256: taskdigest.ComputeSHA256([]byte("helper descriptor")),
		Arguments:        []string{"--fixed"},
		Directory:        workspace,
		Environment:      []string{"LANG=C"},
		OutputLimit:      4096,
	}
	definition.Project = func(_ []byte) (json.RawMessage, error) {
		fixture.projectCalls++
		return json.RawMessage(`{"eligible":true}`), nil
	}
	snapshot, definitionSHA, err := definition.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return workerPath, workerSHA, snapshot, definitionSHA
}

func configure(
	t *testing.T,
	fixture *Fixture,
	request taskspec.TaskRecord,
	workspace, base, runnerOwnership, workerSHA string,
	snapshot providerinspection.InspectionDefinition,
	definitionSHA string,
) {
	t.Helper()
	supervisor := supervisorref.SupervisorRef{
		ClientExecutable:     filepath.Join(base, "pueue"),
		ClientSHA256:         taskdigest.ComputeSHA256([]byte("pueue client")),
		ResolvedConfigSHA256: taskdigest.ComputeSHA256([]byte("pueue resolved config")),
		Endpoint:             filepath.Join(base, "pueue.sock"),
		ConfigPath:           filepath.Join(base, "pueue.yml"),
		ConfigDigest:         taskdigest.ComputeSHA256([]byte("pueue config")),
		ObservedVersion:      "4.0.4",
	}
	binding := inspectioncontract.Binding{
		DefinitionRevision: snapshot.Revision,
		DefinitionSHA256:   definitionSHA,
		HelperExecutable:   snapshot.Executable,
		HelperSHA256:       snapshot.ExecutableSHA256,
		WorkerExecutable:   fixture.workerPath,
		WorkerSHA256:       workerSHA,
		RunnerOwnership:    runnerOwnership,
		Supervisor:         supervisor,
	}
	operation, err := inspectionop.OpenOperation(fixture.Store, request, binding, time.Unix(100, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	fixture.operation = operation
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	profile := inspectioncandidate.Profile(request, workspace, nil)
	fixture.Meta = metarecord.MetaRecord{
		SchemaVersion:      task.SchemaVersion,
		RootID:             request.RootID,
		TaskID:             request.TaskID,
		RequestedConfig:    request.RequestedConfig,
		EffectiveConfig:    profile.Effective,
		Containment:        profile.Effective.Containment,
		Approval:           profile.Effective.Approval,
		ProviderExecutable: profile.Plan.Executable,
		ProviderVersion:    profile.ObservedVersion,
		PublisherBuild:     "app-test",
		PublisherVersion:   "app-test",
		Predicate:          profile.Plan.Predicate,
		SupervisorConfig:   supervisor,
		CreatedAt:          time.Unix(100, 0).UTC().Format(time.RFC3339Nano),
	}
	fixture.candidate = providercandidate.ProfileCandidate{
		Directory:     workspace,
		WritableRoots: nil,
		Inspection:    &snapshot,
		Finalize: func(_ json.RawMessage, _ time.Time) (providerprofile.PreparedProfile, error) {
			fixture.finalizeCalls++
			return profile, nil
		},
	}
}

func recordResults(t *testing.T, fixture *Fixture, workerSuccess bool) {
	t.Helper()
	operation := fixture.operation
	start, err := operation.ClaimStart(time.Unix(101, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err = start.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = operation.Complete(inspectioncontract.ResultEligible, json.RawMessage(`{"eligible":true}`), time.Unix(102, 0).UTC()); err != nil {
		t.Fatal(err)
	}
	if err = operation.RecordReceipt(7); err != nil {
		t.Fatal(err)
	}
	if workerSuccess {
		if err = operation.RecordWorkerSuccess(7); err != nil {
			t.Fatal(err)
		}
	}
}

func WriteExecutable(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o700); err != nil {
		t.Fatal(err)
	}
}

func (f *Fixture) Candidate() providercandidate.ProfileCandidate { return f.candidate }
func (f *Fixture) WorkerPath() string                            { return f.workerPath }
func (f *Fixture) Finalizations() int                            { return f.finalizeCalls }
func (f *Fixture) Projections() int                              { return f.projectCalls }

func (f *Fixture) RequireManagedUpgrade(t *testing.T) {
	t.Helper()
	if err := f.operation.AuthorizeManagedWorkerUpgradeContext(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (f *Fixture) RequireLegacyOwnership(t *testing.T) {
	t.Helper()
	if f.Meta.RunnerOwnership != "" || f.operation.Request().Binding.RunnerOwnership != "" {
		t.Fatal("retry changed immutable legacy ownership")
	}
}
