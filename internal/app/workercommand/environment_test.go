package workercommand_test

import (
	"slices"
	"testing"

	originfixture "github.com/hishamkaram/delegation-layer/internal/app/launchorigin/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"
	"github.com/hishamkaram/delegation-layer/internal/app/workercommand"
	"github.com/hishamkaram/delegation-layer/internal/execution/commandenv"
)

func TestFiniteGuardianWorkerReceivesCapturedOrigin(t *testing.T) {
	store := originfixture.Store(t)
	worker, err := workercommand.Command("/not-started", store.Root, runnerargs.Values{})
	if err != nil {
		t.Fatal(err)
	}
	captured := []string{"CUSTOM=worker", "DELEGATION_LAYER_PROCESS_SCOPE=old-finite-owner"}
	if err = workercommand.PrepareEnvironment(t.Context(), store, worker, captured); err != nil {
		t.Fatal(err)
	}
	originfixture.AssertOrigin(t, worker.Env, store)
	if !slices.Equal(originfixture.WithoutOrigin(worker.Env), commandenv.Inherited(captured, worker.Dir)) {
		t.Fatal("guardian worker lost captured entries before guardian configuration")
	}
	// This checks command preparation only. Guardian owns replacement of its
	// finite marker and the actual child lifecycle; Origin grants neither.
}

func TestFiniteGuardianWorkerRootReplacementRefuses(t *testing.T) {
	store := originfixture.Store(t)
	worker, err := workercommand.Command("/not-started", store.Root, runnerargs.Values{})
	if err != nil {
		t.Fatal(err)
	}
	originfixture.ReplaceRoot(t, store)
	if err = workercommand.PrepareEnvironment(t.Context(), store, worker, []string{}); err == nil || worker.Env != nil {
		t.Fatal("guardian prepared a worker from a replaced root")
	}
}
