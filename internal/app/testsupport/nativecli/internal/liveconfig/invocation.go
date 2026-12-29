package liveconfig

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/diagnostic"
	clienv "github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/environment"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func RequireContext(t *testing.T, parent context.Context) {
	t.Helper()
	if os.Getenv("DELEGATE_TEST_PUEUE") == "" || os.Getenv("DELEGATE_TEST_PUEUED") == "" || runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Fatal("explicit live Codex verification requires the supported native Pueue testkit")
	}
	ctx, cancel := context.WithTimeout(parent, hanglimit.Duration)
	defer cancel()
	source, err := infrastructure.CaptureInvocationSource(ctx)
	if err != nil {
		t.Fatalf("explicit live Codex verification requires an outside invocation: %s", diagnostic.ErrorClass(err))
	}
	if _, nested := source.Origin(); nested {
		t.Fatal("explicit live Codex verification cannot run inside a supervised task")
	}
}

func Environment(original []string, bin, client string) []string {
	path, _ := Value(original, "PATH")
	return clienv.Merge(original, map[string]string{
		"PATH": bin + string(os.PathListSeparator) + filepath.Dir(client) + string(os.PathListSeparator) + path,
	})
}

func Value(environment []string, name string) (string, bool) {
	for _, entry := range environment {
		key, value, found := strings.Cut(entry, "=")
		if found && key == name {
			return value, true
		}
	}
	return "", false
}
