//go:build linux || darwin

package nativeproof

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/proofreceipt"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func exerciseNativeProcessGroup(t *testing.T, plan lifetimeplan.Plan, primitive string, receipt *proofreceipt.Receipt) proofreceipt.Observation {
	t.Helper()
	if plan.Kind() != lifetimebackend.KindProcessGroup || plan.Assurance() != lifetimebackend.AssuranceCooperative {
		t.Fatalf("process-group probe received plan %s/%s", plan.Kind(), plan.Assurance())
	}
	scope, err := lifetime.CreatePrepared(plan)
	if err != nil {
		t.Fatalf("CreatePrepared process-group plan: %v", err)
	}
	fixtureDir := t.TempDir()
	command := exec.Command("sleep", "5")
	command.Dir = fixtureDir
	fixture := &nativeProcessGroupFixture{scope: scope, cmd: command, receipt: receipt}
	t.Cleanup(func() { cleanupNativeProcessGroupFixture(t, fixture) })
	if err = scope.BindOwnerProcess(); err != nil {
		t.Fatalf("BindOwnerProcess: %v", err)
	}
	if err = scope.Configure(fixture.cmd); err != nil {
		t.Fatalf("Configure selected process-group scope: %v", err)
	}
	if err = fixture.cmd.Start(); err != nil {
		t.Fatalf("start selected process-group child: %v", err)
	}
	launchRef, err := scope.ObserveStarted(fixture.cmd.Process.Pid)
	if err != nil {
		t.Fatalf("observe selected process-group child: %v", err)
	}
	fixture.launchRef = launchRef
	fixture.launchObserved = true
	terminateNativeProcessGroupFixture(t, fixture)
	if err := scope.DestroyEmpty(); err != nil {
		proofreceipt.DestroyFailure(receipt, scope)
		t.Fatalf("DestroyEmpty selected process-group scope: %v", err)
	}
	fixture.destroyed = true
	if err := scope.Release(); err != nil {
		proofreceipt.ReleaseFailure(receipt, scope)
		t.Fatalf("Release selected process-group scope: %v", err)
	}
	fixture.released = true
	proofreceipt.Released(receipt)
	scopeIdentifier := scope.Reference().Identifier()
	return proofreceipt.Observation{
		Primitive:       primitive,
		Observed:        "prepared child terminated; command Wait consumed once; scope empty and destroyed",
		ScopeIdentifier: scopeIdentifier,
	}
}

type nativeProcessGroupFixture struct {
	scope          *lifetime.Scope
	cmd            *exec.Cmd
	launchRef      launchidentity.LaunchRef
	launchObserved bool
	waited         bool
	destroyed      bool
	released       bool
	receipt        *proofreceipt.Receipt
}

func terminateNativeProcessGroupFixture(t *testing.T, fixture *nativeProcessGroupFixture) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	terminateErr := fixture.scope.Terminate(ctx, []launchidentity.LaunchRef{fixture.launchRef})
	cancel()
	if terminateErr != nil {
		t.Fatalf("Terminate selected process-group child: %v", terminateErr)
	}
	waitErr := fixture.cmd.Wait()
	fixture.waited = true
	if waitErr == nil {
		t.Fatal("terminated process-group child returned nil Wait error")
	}
	empty, err := fixture.scope.Empty([]launchidentity.LaunchRef{fixture.launchRef})
	if err != nil {
		t.Fatalf("Empty selected process-group scope: %v", err)
	}
	if !empty {
		t.Fatal("selected process-group scope remained populated after Wait")
	}
}

func cleanupNativeProcessGroupFixture(t *testing.T, fixture *nativeProcessGroupFixture) {
	t.Helper()
	if fixture.cmd.Process != nil && !fixture.waited {
		ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
		refs := []launchidentity.LaunchRef(nil)
		if fixture.launchObserved {
			refs = []launchidentity.LaunchRef{fixture.launchRef}
		}
		if err := fixture.scope.Terminate(ctx, refs); err != nil {
			t.Errorf("cleanup process-group Terminate: %v", err)
		}
		cancel()
		if err := fixture.cmd.Wait(); err != nil {
			t.Logf("cleanup process-group child exited with: %v", err)
		}
		fixture.waited = true
	}
	if !fixture.destroyed {
		if err := fixture.scope.DestroyEmpty(); err != nil {
			if fixture.receipt != nil {
				proofreceipt.DestroyFailure(fixture.receipt, fixture.scope)
			}
			t.Errorf("cleanup process-group DestroyEmpty: %v", err)
			return
		}
		fixture.destroyed = true
	}
	if !fixture.released {
		if err := fixture.scope.Release(); err != nil {
			if fixture.receipt != nil {
				proofreceipt.ReleaseFailure(fixture.receipt, fixture.scope)
			}
			t.Errorf("cleanup process-group Release: %v", err)
			return
		}
		fixture.released = true
		proofreceipt.Released(fixture.receipt)
	}
}
