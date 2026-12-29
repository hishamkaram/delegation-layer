package nativepair

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	processplacement "github.com/hishamkaram/delegation-layer/internal/lifetime/placement"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// Require selects the original Pueue pair for an outside invocation.
func Require(t *testing.T) (string, string) {
	t.Helper()
	return RequireWithin(t, t.Context())
}

// RequireWithin checks native eligibility under the caller’s work budget.
func RequireWithin(t *testing.T, parent context.Context) (string, string) {
	t.Helper()
	client, daemon := os.Getenv("DELEGATE_TEST_PUEUE"), os.Getenv("DELEGATE_TEST_PUEUED")
	if client == "" || daemon == "" {
		t.Skip("actual public CLI native test requires both original Pueue testkit paths")
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("actual public CLI native restart requires a supported Unix host")
	}
	ctx, cancel := context.WithTimeout(parent, hanglimit.Duration)
	defer cancel()
	source, err := infrastructure.CaptureInvocationSource(ctx)
	if err != nil {
		if errors.Is(err, processplacement.ErrTaskContained) {
			t.Skip("actual public CLI restart requires an outside invocation; current process is task-contained")
		}
		t.Fatalf("outside invocation could not be observed: %v", err)
	}
	if _, nested := source.Origin(); nested {
		t.Skip("actual public CLI restart requires an outside invocation; inherited origin is preserved")
	}
	return originalPair(t, client, daemon)
}

func originalPair(t *testing.T, client, daemon string) (string, string) {
	t.Helper()
	selected := []string{client, daemon}
	for index, path := range selected {
		resolved, resolveErr := filepath.EvalSymlinks(path)
		if resolveErr != nil || !filepath.IsAbs(resolved) {
			t.Fatalf("native testkit path unavailable: %v", resolveErr)
		}
		info, statErr := os.Stat(resolved)
		if statErr != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
			t.Fatalf("native testkit executable unavailable: %v", statErr)
		}
		selected[index] = resolved
	}
	if filepath.Dir(selected[0]) != filepath.Dir(selected[1]) || filepath.Base(selected[0]) != "pueue" || filepath.Base(selected[1]) != "pueued" {
		t.Fatal("native testkit must select its original adjacent pueue/pueued roles")
	}
	return selected[0], selected[1]
}
