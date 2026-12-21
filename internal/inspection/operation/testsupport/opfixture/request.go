package opfixture

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	pueuefixture "github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func New(t *testing.T) (*taskdir.Store, taskspec.TaskRecord, contract.Binding) {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	Must(t, err)
	t.Cleanup(func() { Must(t, store.Close()) })
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	Must(t, err)
	taskID := strings.Repeat("a", 32)
	brief := []byte("inspection brief")
	request := taskspec.TaskRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        store.RootID,
		TaskID:        taskID,
		Provider:      "fixture:test",
		Mode:          "read-only",
		CanonicalCwd:  workspace,
		RequestedConfig: taskrequest.TaskConfig{
			Permission: "read-only",
			Budget:     "1m0s",
		},
		BudgetNanos: int64(time.Minute), BriefSHA256: taskdigest.ComputeSHA256(brief), BriefLength: int64(len(brief)),
	}
	digest := strings.Repeat("a", 64)
	binding := contract.Binding{
		DefinitionRevision: "inspection-v1",
		DefinitionSHA256:   digest,
		HelperExecutable:   "/usr/local/bin/inspection-helper",
		HelperSHA256:       digest,
		WorkerExecutable:   "/usr/local/bin/inspection-worker",
		WorkerSHA256:       digest,
		Supervisor: supervisorref.SupervisorRef{
			ClientExecutable:     "/usr/local/bin/pueue",
			ClientSHA256:         digest,
			ResolvedConfigSHA256: digest,
			Endpoint:             "/private/pueue.sock",
			ConfigPath:           "/private/pueue.yml",
			ConfigDigest:         digest,
			ObservedVersion:      pueuefixture.FixtureVersion,
		},
	}
	return store, request, binding
}

func Must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
