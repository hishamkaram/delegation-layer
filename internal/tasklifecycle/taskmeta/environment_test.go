package taskmeta_test

import (
	"testing"

	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestNewMetaPreservesInheritedEnvironmentMarker(t *testing.T) {
	meta := taskmeta.NewMeta(taskspec.TaskRecord{}, providerprofile.PreparedProfile{Plan: execution.Plan{}}, supervisorref.SupervisorRef{}, "", "", "")
	if meta.Environment != nil {
		t.Fatalf("inherited environment was materialized: %#v", meta.Environment)
	}
	if meta.EnvironmentRecorded {
		t.Fatal("inherited environment was marked as explicitly recorded")
	}

	explicitEmpty := taskmeta.NewMeta(taskspec.TaskRecord{}, providerprofile.PreparedProfile{Plan: execution.Plan{Environment: []string{}}}, supervisorref.SupervisorRef{}, "", "", "")
	if explicitEmpty.Environment == nil {
		t.Fatal("explicit empty environment lost its distinction from inheritance")
	}
	if !explicitEmpty.EnvironmentRecorded {
		t.Fatal("explicit empty environment was not marked as recorded")
	}
}
