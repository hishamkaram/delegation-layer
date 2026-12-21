package pi

import (
	"os"
	"path/filepath"
	"testing"

	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pienv "github.com/hishamkaram/delegation-layer/internal/provider/pi/environment"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestNativeProfilePreparationRejectsProjectMigrationState(t *testing.T) {
	workspace := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspace, ".pi", "commands"), 0o700); err != nil {
		t.Fatal(err)
	}
	agentDir := filepath.Join(t.TempDir(), "agent")
	if err := os.Mkdir(agentDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sessionDir := filepath.Join(agentDir, "sessions")
	request := taskspec.TaskRecord{CanonicalCwd: workspace, Mode: picontract.ModeReadOnly}
	_, err := historicalArguments([]string{"--mode", "json"}, request,
		pienv.Profile{AgentDir: agentDir, SessionDir: sessionDir}, nativeCurrentProfile)
	if err == nil {
		t.Fatal("native profile accepted startup migration state")
	}
}

func TestHistoricalAndWorkspaceProfilesPreserveProjectMigrationState(t *testing.T) {
	workspace := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspace, ".pi", "commands"), 0o700); err != nil {
		t.Fatal(err)
	}
	agentDir := filepath.Join(t.TempDir(), "agent")
	if err := os.Mkdir(agentDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sessionDir := filepath.Join(agentDir, "sessions")
	environment := pienv.Profile{AgentDir: agentDir, SessionDir: sessionDir}
	for _, profile := range []profileKind{nativeHistoricalProfile, nativeCurrentProfile} {
		request := taskspec.TaskRecord{CanonicalCwd: workspace, Mode: picontract.ModeWorkspaceWrite}
		if _, err := historicalArguments([]string{"--mode", "json"}, request, environment, profile); err != nil {
			t.Fatalf("profile %d rejected provider-owned migration state: %v", profile, err)
		}
	}
}
