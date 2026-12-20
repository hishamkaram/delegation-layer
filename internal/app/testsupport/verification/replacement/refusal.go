package replacement

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/launchorigin"
	originfixture "github.com/hishamkaram/delegation-layer/internal/app/launchorigin/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/verification/internal/scenario"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	execexpiry "github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	workspaceworker "github.com/hishamkaram/delegation-layer/internal/workspaces/worker"
)

type operationalCommandLifetime struct {
	seen    [][]string
	refusal error
}

func (l *operationalCommandLifetime) StartCommand(command *exec.Cmd, _ func() error) error {
	l.seen = append(l.seen, slices.Clone(command.Env))
	return l.refusal
}
func (*operationalCommandLifetime) FinishCommand(context.Context, *exec.Cmd) error { return nil }
func (*operationalCommandLifetime) Terminate(context.Context) error                { return nil }
func (*operationalCommandLifetime) CloseTask(context.Context) error                { return nil }

type operationalCommandStopper struct{}

func (operationalCommandStopper) PrepareBudget(time.Time) (execexpiry.BudgetRequest, error) {
	return func(context.Context) error { return nil }, nil
}

func RefusesBeforeStart(t *testing.T, open scenario.OpenStore) {
	store, operation, _ := scenario.New(t, open, []string{"/not-started"})
	prepare := launchorigin.Prepare(store)
	originfixture.ReplaceRoot(t, store)
	lifetime := &operationalCommandLifetime{refusal: errors.New("unexpected native boundary")}
	workErr, stopErr := execution.RunSupervised(time.Now().Add(time.Minute), execution.SupervisedOptions{Stopper: operationalCommandStopper{}, Lifetime: lifetime, PrepareEnvironment: prepare}, func(scope execution.PreflightScope) error {
		_, err := workspaceworker.RunAction(scope, store, operation, []string{})
		return err
	})
	if workErr == nil || stopErr != nil || len(lifetime.seen) != 0 {
		t.Fatalf("replaced root reached native boundary: %v %v starts=%d", workErr, stopErr, len(lifetime.seen))
	}
}
