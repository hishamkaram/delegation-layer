package invocationorigin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
)

func Create(t *testing.T) (infraorigin.Origin, []string) {
	t.Helper()
	origin, err := infraorigin.NewOrigin(filepath.Join(t.TempDir(), "unopened-origin"), strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	environment, err := infraorigin.WithOrigin([]string{"INVOCATION_SELECTED=configuration"}, origin)
	if err != nil {
		t.Fatal(err)
	}
	return origin, environment
}

func Set(t *testing.T, environment []string) {
	t.Helper()
	for _, entry := range environment {
		key, value, found := strings.Cut(entry, "=")
		if found && key == infraorigin.OriginEnvironment {
			t.Setenv(key, value)
			return
		}
	}
	t.Fatal("fixture has no origin locator")
}

func Unset(t *testing.T) {
	t.Helper()
	previous, present := os.LookupEnv(infraorigin.OriginEnvironment)
	t.Cleanup(func() {
		var err error
		if present {
			err = os.Setenv(infraorigin.OriginEnvironment, previous)
		} else {
			err = os.Unsetenv(infraorigin.OriginEnvironment)
		}
		if err != nil {
			t.Error("restore invocation origin environment")
		}
	})
	if err := os.Unsetenv(infraorigin.OriginEnvironment); err != nil {
		t.Fatal("unset invocation origin environment")
	}
}
