package gatewaycommand

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/connectorlease"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/installation"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/sdk"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/testcontext"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestGatewayIdentityOnlyIsNotAnActiveConnector(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f := newUpgradeFixture(t)
	response, code := f.run(t, false)
	requireCompletedGatewayUpgrade(t, response, code)
	f.dependencies.Client = connectorlease.Handoff{}
	f.dependencies.Environment = []string{"PATH=/usr/bin:/bin"}
	deps := f.dependencies
	ctx := testcontext.Bounded(t)
	saved, err := installation.Inspect(ctx, f.root, "", f.newExecutable, deps)
	if err != nil || saved.Active || saved.GatewayID == "" {
		t.Fatalf("expected stopped enrolled connector: %v", err)
	}

	// Hold the real SDK identity as credential inspection does. No Delegate
	// connector owns it. Never call Serve or reach the remote endpoint.
	var holder sdk.Runtime
	holder, err = deviceclient.OpenRuntime(ctx, f.profile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if holder != nil {
			if closeErr := holder.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}
	})
	if idle, probeErr := deviceclient.RuntimeInactive(ctx, f.profile); probeErr != nil || idle {
		t.Fatalf("expected SDK contention: %v", probeErr)
	}

	// Preserve the obligation to restore a manual connector on login.
	saved.Active = true
	f.checkUnconfirmed(t, saved)
	// With the identity held continuously, only the connector claim changes.
	holder, err = connectorlease.Claim(ctx, f.profile, holder)
	if err != nil {
		t.Fatal(err)
	}
	f.checkConfirmed(t, ctx)
	if err = holder.Close(); err != nil {
		t.Fatal(err)
	}
	holder = nil
	if needed, checkErr := installation.ShouldResume(ctx, saved, deps); checkErr != nil || !needed {
		t.Fatalf("lost manual restart after credential lease released: %v", checkErr)
	}
}

func (f *upgradeFixture) checkUnconfirmed(t *testing.T, saved installation.Snapshot) {
	t.Helper()
	deps := f.dependencies
	for name, observe := range map[string]func(context.Context) error{
		"snapshot": func(ctx context.Context) error {
			_, e := installation.Inspect(ctx, f.root, "", f.newExecutable, deps)
			return e
		},
		"login": func(ctx context.Context) error {
			_, e := installation.ShouldResume(ctx, saved, deps)
			return e
		},
		"confirmation": func(ctx context.Context) error {
			return installation.Resume(ctx, saved, f.newExecutable, deps)
		},
	} {
		t.Run(name, func(t *testing.T) {
			var err error
			for budget := range hanglimit.Budgets {
				bounded, stop := context.WithTimeout(t.Context(), budget)
				err = observe(bounded)
				stop()
				if errors.Is(err, servicefault.ErrPending) {
					return
				}
				if !errors.Is(err, context.DeadlineExceeded) {
					break
				}
			}
			t.Errorf("accepted an unconfirmed connector or lost the pending state: %v", err)
		})
	}
}

func (f *upgradeFixture) checkConfirmed(t *testing.T, ctx context.Context) {
	t.Helper()
	deps := f.dependencies
	live, err := installation.Inspect(ctx, f.root, "", f.newExecutable, deps)
	if err != nil || !live.Active {
		t.Fatalf("lost confirmed owner: %v", err)
	}
	if needed, checkErr := installation.ShouldResume(ctx, live, deps); checkErr != nil || needed {
		t.Fatalf("duplicate start for confirmed owner: %v", checkErr)
	}
	if err = installation.Resume(ctx, live, f.newExecutable, deps); err != nil {
		t.Fatal(err)
	}
}
