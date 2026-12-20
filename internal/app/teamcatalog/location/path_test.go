package location

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
)

type settings struct {
	Environment     []string
	TeamCatalogPath string
}

func TestTeamsCatalogPathUsesCapturedEnvironmentAndInjection(t *testing.T) {
	dir := t.TempDir()
	deps := settings{Environment: []string{"HOME=" + dir, "XDG_CONFIG_HOME=" + filepath.Join(dir, "captured"), "AppData=" + filepath.Join(dir, "captured")}}
	path, err := Resolve(deps.TeamCatalogPath, deps.Environment)
	configDir := filepath.Join(dir, "captured")
	if runtime.GOOS == "darwin" || runtime.GOOS == "ios" {
		configDir = filepath.Join(dir, "Library", "Application Support")
	}
	want, canonicalErr := config.CanonicalizePath(filepath.Join(configDir, "delegation-layer-catalog", "teams.sqlite"))
	if err != nil || canonicalErr != nil || path != want {
		t.Fatalf("captured catalog path=%s want=%s err=%v/%v", path, want, err, canonicalErr)
	}
	deps.TeamCatalogPath = filepath.Join(dir, "injected.sqlite")
	injected, err := Resolve(deps.TeamCatalogPath, deps.Environment)
	want, canonicalErr = config.CanonicalizePath(deps.TeamCatalogPath)
	if err != nil || canonicalErr != nil || injected != want {
		t.Fatalf("injected catalog path=%s want=%s err=%v/%v", injected, want, err, canonicalErr)
	}
	for _, invalid := range []settings{{}, {Environment: []string{}}, {TeamCatalogPath: "relative"}} {
		if _, err = Resolve(invalid.TeamCatalogPath, invalid.Environment); err == nil {
			t.Fatalf("accepted missing/relative configuration: %+v", invalid)
		}
	}
}
