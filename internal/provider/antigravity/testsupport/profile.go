package testsupport

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	agyproject "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/project"
)

func Profile(t *testing.T) (string, string) {
	t.Helper()
	base := Root(t)
	home, workspace := filepath.Join(base, "home"), filepath.Join(base, "workspace")
	for _, path := range []string{workspace, filepath.Join(home, ".gemini", "config", "projects"), filepath.Join(home, ".gemini", "antigravity-cli", "cache")} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	WriteSettings(t, home, workspace, "initial-model")
	Write(t, filepath.Join(home, ".gemini", "config", "config.json"), []byte(`{"userSettings":{"remoteControlHostname":"fixture"}}`))
	Write(t, filepath.Join(home, ".gemini", "config", "projects", "default-cli-project.json"), []byte(`{"id":"default-cli-project","name":"CLI Project","projectResources":{}}`))
	Write(t, filepath.Join(home, ".gemini", "antigravity-cli", "cache", "default_project_id.txt"), []byte(agyproject.DefaultID))
	return home, workspace
}

func WriteSettings(t *testing.T, home, workspace, model string) {
	t.Helper()
	encoded, err := json.Marshal(map[string]any{"model": model, "trustedWorkspaces": []string{workspace}})
	if err != nil {
		t.Fatal(err)
	}
	Write(t, filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"), encoded)
}
