package worktreegate

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// This fixture proves native descriptor inheritance through the production
// launch wrapper and command runner. It does not claim guardian scope closure.
type Scope struct {
	Context context.Context
	Runner  string
	abort   bool
	facts   *budgetFacts
}

type budgetFacts struct {
	budgetRequested atomic.Bool
	budgetCompleted atomic.Bool
}

func New(t *testing.T) Scope {
	t.Helper()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	runner, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	runner, err = filepath.EvalSymlinks(runner)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	return Scope{Context: ctx, Runner: runner}
}
