package installationupgrade

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/services"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/connectorlease"
	gateway "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/installation"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/rootcontext"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/enrollment"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/testcontext"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
)

func rollbackConnector(t *testing.T, rt Runtime, active bool) (activation.Change, gateway.Snapshot, func()) {
	t.Helper()
	c := interrupted(t, activation.Preparing)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	ctx := testcontext.Bounded(t)
	// A failure on the first root can abort preparation before the second
	// root's connector has finished closing in response to Preparing.
	root := c.Roots[1]
	executable := filepath.Join(c.Installation.Bin, "delegate")
	profile := enrollConnector(t, root, executable)
	var release func()
	if active {
		release = claimConnector(t, ctx, profile)
	}
	snapshot, err := rt.Services.Inspect(ctx, activation.Binding{Root: root, Installation: c.Installation}, c.Installation.Bin)
	if err != nil || len(snapshot.Gateways) != 1 || snapshot.Gateways[0].Active != active || snapshot.Gateways[0].Managed {
		t.Fatalf("expected a manual connector with active=%t: %v", active, err)
	}
	if err = activation.WithLease(ctx, func(l *activation.Lease) error {
		o := operation{lease: l}
		if loadErr := o.load(l.Snapshot().Change); loadErr != nil {
			return loadErr
		}
		o.plan.Participants[1].Services = snapshot
		o.report.Reason = "service_pause_failed"
		return o.saveFailure(activation.Restoring)
	}); err != nil {
		t.Fatal(err)
	}
	return c, snapshot.Gateways[0], release
}

// runWithinSecond runs one rollback attempt with a one-second budget on a
// synctest clock. The bubble's clock advances only while every goroutine is
// durably blocked, so a slow host cannot spend the budget on record I/O, while
// an attempt that polls for another owner still runs out of it.
func runWithinSecond(t *testing.T, rt Runtime, request Request) (Report, error) {
	t.Helper()
	var got Report
	var err error
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		got, err = rt.Run(ctx, request)
	})
	return got, err
}

func requirePendingRollback(t *testing.T, rt Runtime, c activation.Change) {
	t.Helper()
	rt.Login.Hosts = unexpectedLaunch(t)
	disarmed := false
	rt.Login.Disarm = func(context.Context, string, string) error { disarmed = true; return nil }
	request := Request{Login: c.Operation}
	// Keep both leases through the entire attempt. A stale owner cannot
	// acknowledge a restart, even when the selected executable is unchanged.
	got, err := runWithinSecond(t, rt, request)
	if !errors.Is(err, servicefault.ErrPending) || !slices.Contains(diagnostic.Codes(err), "gateway_pause_unconfirmed") ||
		got.Phase != activation.Restoring || got.Reason != "service_pause_failed" || got.Gateway == "checked" || disarmed {
		t.Fatalf("rollback accepted an exiting connector or lost pause evidence: %+v %v", got, err)
	}
	state, err := activation.Read()
	if err != nil || state.Change == nil || state.Change.Operation != c.Operation || state.Change.Phase != activation.Restoring {
		t.Fatalf("rollback lost the paused operation: %v", err)
	}
}

func TestRollbackWaitsForExitingGatewayBeforeReturning(t *testing.T) {
	rt := Runtime{Services: services.Runtime{Registry: predicate.Default(), Environment: []string{"PATH=/usr/bin:/bin"}}}
	rt.Owners.Registry = rt.Services.Registry
	c, snapshot, release := rollbackConnector(t, rt, true)
	requirePendingRollback(t, rt, c)
	release()
	disarmed := false
	rt.Login.Disarm = func(context.Context, string, string) error { disarmed = true; return nil }
	starts := 0
	rt.Login.Hosts = func(operation string) services.Start {
		return func(ctx context.Context, exe string, args []string) error {
			current, readErr := activation.Read()
			if readErr != nil || current.Change == nil || current.Change.Phase != activation.Returning ||
				operation != c.Operation || exe != snapshot.Previous || !slices.Equal(args, snapshot.LoginArgs(snapshot.Root, operation)) {
				t.Fatalf("unexpected connector restart: %v", readErr)
			}
			starts++
			claimConnector(t, ctx, snapshot.Profile)
			return nil
		}
	}
	got, err := rt.Run(testcontext.Bounded(t), Request{Login: c.Operation})
	if !errors.Is(err, ErrRestored) || got.State != "restored" || got.Gateway != "checked" || starts != 1 || !disarmed {
		t.Fatalf("rollback failed after release: %+v %v starts=%d", got, err, starts)
	}
	assertCleared(t)
}

func TestRollbackDoesNotWaitForStoppedGatewayCredentialReader(t *testing.T) {
	rt := Runtime{Services: services.Runtime{Registry: predicate.Default(), Environment: []string{"PATH=/usr/bin:/bin"}}}
	rt.Owners.Registry = rt.Services.Registry
	c, snapshot, _ := rollbackConnector(t, rt, false)
	rt.Login.Hosts = unexpectedLaunch(t)
	rt.Login.Disarm = func(context.Context, string, string) error { return nil }
	// A credential reader owns only the SDK identity. This profile has no
	// restart intent, so it cannot acknowledge a restart in error.
	reader, err := deviceclient.OpenRuntime(testcontext.Bounded(t), snapshot.Profile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	got, err := runWithinSecond(t, rt, Request{Login: c.Operation})
	if !errors.Is(err, ErrRestored) || got.State != "restored" || got.Gateway != "" {
		t.Fatalf("inactive profile blocked rollback: %+v %v", got, err)
	}
	assertCleared(t)
}

func enrollConnector(t *testing.T, root, executable string) string {
	t.Helper()
	_, observed, err := rootcontext.Inspect(t.Context(), root, predicate.Default(), true)
	if err != nil {
		t.Fatal(err)
	}
	server := enrollment.New(t)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	token := struct {
		Token  string    `json:"token"`
		Device string    `json:"device_id"`
		Expiry time.Time `json:"expires_at"`
	}{base64.RawURLEncoding.EncodeToString(make([]byte, 32)), "upgrade-device", time.Now().Add(time.Hour)}
	wire, err := json.Marshal(token)
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(root, "gateway")
	_, err = deviceclient.Connect(testcontext.Bounded(t), deviceclient.ConnectOptions{
		GatewayURL: server.URL(), PrivateCAFile: ca, EnrollmentTokenReader: bytes.NewReader(wire),
		ProfileDirectory: profile, DeviceName: "rollback", DelegateExecutable: executable,
		DelegateRoot: root, DelegateRootContext: observed.RootToken,
	})
	if err != nil {
		t.Fatal(err)
	}
	return profile
}

// Never serve remote work. Hold the same SDK and connector leases as a
// foreground owner until the test explicitly lets it finish closing.
func claimConnector(t *testing.T, ctx context.Context, profile string) func() {
	t.Helper()
	identity, err := deviceclient.OpenRuntime(ctx, profile)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := connectorlease.Claim(ctx, profile, identity)
	closeOwner := func() {
		if owner != nil {
			if closeErr := owner.Close(); closeErr != nil {
				t.Error(closeErr)
			}
			owner = nil
		}
	}
	t.Cleanup(closeOwner)
	if err != nil {
		t.Fatal(err)
	}
	return closeOwner
}
