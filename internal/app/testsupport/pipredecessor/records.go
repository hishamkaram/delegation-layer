package pipredecessor

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/continuationidentity"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/successorhistory"
	"github.com/hishamkaram/delegation-layer/internal/config"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Create(t *testing.T, fixture successorhistory.State, supervisor supervisorref.SupervisorRef) *taskspec.TaskRecord {
	t.Helper()
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(t.TempDir(), "home")
	if err = os.MkdirAll(filepath.Join(home, ".pi", "agent", "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	const id = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const sessionID = "11111111-1111-4111-8111-111111111111"
	brief := []byte("continue this exact Pi session")
	requested := taskrequest.TaskConfig{Permission: config.ModeReadOnly, Budget: "1m0s"}
	digest := taskdigest.ComputeSHA256([]byte("Pi continuation compatibility"))
	request := &taskspec.TaskRecord{
		SchemaVersion: task.SchemaVersion, RootID: fixture.Store.RootID, TaskID: id,
		Provider: picontract.Provider, Mode: config.ModeReadOnly, CanonicalCwd: workspace,
		RequestedConfig: requested, BudgetNanos: int64(time.Minute),
		BriefSHA256: taskdigest.ComputeSHA256(brief), BriefLength: int64(len(brief)),
	}
	meta := &metarecord.MetaRecord{
		SchemaVersion: task.SchemaVersion, RootID: fixture.Store.RootID, TaskID: id,
		RequestedConfig: requested,
		EffectiveConfig: effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: digest},
		Containment:     "fixture-only", Approval: "never",
		ProviderExecutable: filepath.Join(fixture.Store.Root, "pi"), ProviderVersion: "fixture-v1",
		RunnerExecutable: filepath.Join(fixture.Store.Root, "delegate-run"), RunnerOwnership: metarecord.RunnerOwnershipManaged,
		PublisherBuild: "fixture-build", PublisherVersion: "fixture-v1",
		Environment: []string{"HOME=" + home, "PATH=/usr/bin:/bin"}, EnvironmentRecorded: true,
		Predicate: picontract.Reference(), SupervisorConfig: supervisor,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	td, err := fixture.Store.CreateTask(id, request, brief, meta)
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := continuationidentity.Record(t, td, request.Provider, sessionID); writeErr != nil {
		t.Fatal(writeErr)
	}
	if err = td.Close(); err != nil {
		t.Fatal(err)
	}
	return request
}
