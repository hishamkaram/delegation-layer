package profilefixture

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	cxauthfixture "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/authfixture"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func Reconstruction(t *testing.T) (taskspec.TaskRecord, time.Time) {
	t.Helper()
	home := t.TempDir()
	workspace := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(filepath.Join(workspace, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	workspace, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cliDir := t.TempDir()
	cliPath := filepath.Join(cliDir, "codex")
	if err := os.WriteFile(cliPath, []byte("codex fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", cliDir)
	codexHome := filepath.Join(home, ".codex")
	t.Setenv("CODEX_HOME", codexHome)
	now := time.Now()
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexHome, "auth.json"), cxauthfixture.Marshal(t, cxauthfixture.Auth(t, now, "pro")), 0o600); err != nil {
		t.Fatal(err)
	}

	request := Request()
	request.CanonicalCwd = workspace
	return request, now
}
