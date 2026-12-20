package execution

import (
	"context"
	"errors"
	"os/exec"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/projectfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
)

func TestFinalEnvironmentZeroConfiguredScopeRefuses(t *testing.T) {
	calls := 0
	scope := PreflightScope{prepareEnvironment: func(context.Context, []string) ([]string, error) { calls++; return []string{}, nil }}
	if _, err := scope.PrepareEnvironment([]string{}); !errors.Is(err, context.Canceled) || calls != 0 {
		t.Fatalf("zero scope prepared environment: calls=%d err=%v", calls, err)
	}
}

func TestOrdinaryPreflightPreservesProviderHomeHelper(t *testing.T) {
	custody, _, _ := projectfixture.Path(t)
	lifetime := &projectfixture.Gate{}
	starts := 0
	scope := PreflightScope{ctx: t.Context(), project: custody, lifetime: lifetime, start: func(start func() error) error { return start() }}
	runfixture.Require(t, scope.StartCommand(&exec.Cmd{Dir: t.TempDir()}, func() error { starts++; return nil }))
	if starts != 1 || lifetime.OrdinaryStarts() != 1 || lifetime.ProjectStarts() != 0 {
		t.Fatal("ordinary provider-home helper changed its existing lifetime route")
	}
	runfixture.Require(t, lifetime.CloseTask(context.WithoutCancel(t.Context())))
}
