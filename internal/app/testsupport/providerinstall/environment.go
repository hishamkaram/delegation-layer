package providerinstall

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	taskenv "github.com/hishamkaram/delegation-layer/internal/task/environment"
)

// Inert places an inert provider CLI as the only PATH
// entry in a captured environment so production preparation resolves a stable
// executable identity without changing the process environment.
func Inert(t *testing.T, executable string) []string {
	t.Helper()
	home := supervisorfixturepaths.CanonicalTempDir(t)
	if err := os.WriteFile(filepath.Join(home, executable), []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	environment := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		return strings.HasPrefix(entry, "HOME=") || strings.HasPrefix(entry, "PATH=")
	})
	environment = append(environment, "HOME="+home, "PATH="+home)
	if err := taskenv.ValidateEnvironment(environment); err != nil {
		t.Fatalf("provider fixture environment: %v", err)
	}
	return environment
}
