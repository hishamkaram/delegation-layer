package selection

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorconfig "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestObserveAdmissionExecutionTargetKeepsExternalConfigUnknown(t *testing.T) {
	root := t.TempDir()
	external := filepath.Join(t.TempDir(), "pueue.yml")
	saved := supervisorref.SupervisorRef{ConfigPath: external}
	tests := []struct {
		name      string
		selection supervisorconfig.AdmissionSelection
		cause     error
	}{
		{name: "explicit config", selection: supervisorconfig.AdmissionSelection{ConfigPath: external}},
		{name: "launch scope config", selection: supervisorconfig.AdmissionSelection{EnvironmentConfigPath: external}},
		{name: "saved external supervisor", selection: supervisorconfig.AdmissionSelection{SavedSupervisor: &saved}},
		{name: "relative scope config", selection: supervisorconfig.AdmissionSelection{EnvironmentConfigPath: "relative/pueue.yml"}, cause: queueprotocol.ErrConfiguration},
		{name: "explicit private collision", selection: supervisorconfig.AdmissionSelection{ConfigPath: supervisorroot.ConfigPath(root)}, cause: queueprotocol.ErrConfiguration},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			target, err := ObserveAdmissionExecutionTarget(context.Background(), test.selection, root, supervisorconfig.AdmissionOptions{})
			if !errors.Is(err, pueue.ErrExecutionTargetUnverified) {
				t.Fatalf("observation error = %v, want ErrExecutionTargetUnverified", err)
			}
			if test.cause != nil && !errors.Is(err, test.cause) {
				t.Fatalf("observation error = %v, want cause %v", err, test.cause)
			}
			if target.State() != pueue.ExecutionTargetUnknown || target.PID() != 0 {
				t.Fatalf("target = %+v, want unknown", target)
			}
		})
	}
	for _, path := range []string{external, filepath.Join(root, ".supervisor")} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("observation created %s: %v", path, err)
		}
	}
}

func TestObserveAdmissionExecutionTargetReportsColdPrivateAbsence(t *testing.T) {
	root := t.TempDir()
	target, err := ObserveAdmissionExecutionTarget(context.Background(), supervisorconfig.AdmissionSelection{}, root, supervisorconfig.AdmissionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if target.State() != pueue.ExecutionTargetAbsent {
		t.Fatalf("target = %+v, want absent", target)
	}
	if _, err = os.Lstat(filepath.Join(root, ".supervisor")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("observation created the private supervisor directory: %v", err)
	}
}
