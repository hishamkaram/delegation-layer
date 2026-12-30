package installation_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/servicefixture"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/installation"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/rootcontext"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/commandfixture"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/sdkfixture"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

type connector struct {
	sdkfixture.Client
	inactive bool
	policy   int
	changed  int
}

func (c *connector) RuntimeInactive(context.Context, string) (bool, error) { return c.inactive, nil }

func (c *connector) PreviewProfileMigration(context.Context, string) (deviceclient.ProfileMigrationPreview, error) {
	return deviceclient.ProfileMigrationPreview{FromVersion: 4, ToVersion: 4, ExecutionPolicies: c.policy, GatewayID: "gateway"}, nil
}

func (c *connector) Status(context.Context, string) (deviceclient.ConnectionStatus, error) {
	return deviceclient.ConnectionStatus{GatewayID: "gateway", DeviceID: "device", CredentialGeneration: 2, IdentityInUse: !c.inactive}, nil
}

func (c *connector) UpdateInstallationSelection(_ context.Context, _ string, before, after deviceclient.InstallationSelection) error {
	if before != c.Local.InstallationSelection() || before.DelegateRoot != after.DelegateRoot || before.DelegateRootContext != after.DelegateRootContext || !c.inactive {
		return deviceclient.ErrConflict
	}
	c.changed++
	c.Local.DelegateExecutable = after.DelegateExecutable
	return nil
}

func manualFixture(t *testing.T) (context.Context, *connector, options.Dependencies) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	t.Cleanup(cancel)
	root, observed, err := rootcontext.Inspect(ctx, filepath.Join(t.TempDir(), "state"), predicate.Default(), true)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(root, "gateway"), 0o700); err != nil {
		t.Fatal(err)
	}
	client := &connector{}
	deps := commandfixture.Dependencies(t, client)
	deps.Environment = []string{"PATH=/usr/bin:/bin"}
	client.Local = deviceclient.LocalContextInfo{DelegateRoot: root, DelegateRootContext: observed.RootToken, DelegateExecutable: deps.Executable}
	return ctx, client, deps
}

func TestLoginRebindsOnceAndRestoresOnlyFormerManualOwner(t *testing.T) {
	ctx, c, deps := manualFixture(t)
	root := c.Local.DelegateRoot
	s, err := installation.Inspect(ctx, root, "", deps.Executable, deps)
	if err != nil || !s.Active || s.Managed || s.PATH != "" {
		t.Fatalf("manual snapshot %+v %v", s, err)
	}
	c.inactive = true
	if err = installation.Pause(ctx, s, deps); err != nil {
		t.Fatal(err)
	}
	next, err := verifiedexec.LocatePath("/usr/bin/false")
	if err != nil {
		t.Fatal(err)
	}
	if err = installation.PrepareLogin(ctx, s, next, deps); err != nil {
		t.Fatal(err)
	}
	if needed, checkErr := installation.ShouldResume(ctx, s, deps); checkErr != nil || !needed {
		t.Fatalf("lost login owner %v", checkErr)
	}
	const id = "upgrade-v1:0123456789abcdef0123456789abcdef"
	want := []string{"--root", root, "gateway", "serve", "--profile", filepath.Join(root, "gateway"), "--gateway-handoff=" + id}
	if !slices.Equal(s.LoginArgs(root, id), want) {
		t.Fatal("login command changed profile or requested enrollment")
	}
	c.inactive = false
	if err = installation.Resume(ctx, s, next, deps); err != nil || c.changed != 1 || c.Local.DelegateExecutable != next {
		t.Fatalf("handoff count %d err %v", c.changed, err)
	}
}

func TestStoppedGatewayAndPolicyRemovalAreNotActivated(t *testing.T) {
	ctx, c, deps := manualFixture(t)
	c.inactive = true
	c.policy = 1
	if _, err := installation.Inspect(ctx, c.Local.DelegateRoot, "", deps.Executable, deps); !errors.Is(err, deviceclient.ErrMigrationAcceptanceRequired) {
		t.Fatalf("policy was accepted: %v", err)
	}
	c.policy = 0
	s, err := installation.Inspect(ctx, c.Local.DelegateRoot, "", deps.Executable, deps)
	if err != nil || s.Active || s.LoginArgs(c.Local.DelegateRoot, "upgrade-v1:0123456789abcdef0123456789abcdef") != nil {
		t.Fatalf("stopped snapshot %+v %v", s, err)
	}
	if err = installation.CheckOffer(ctx, s.Root, "", deps.Executable, deps); err != nil {
		t.Fatalf("valid offer refused: %v", err)
	}
	c.Local.DelegateRootContext = "different"
	if err = installation.CheckOffer(ctx, s.Root, "", deps.Executable, deps); !prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch) || c.changed != 0 {
		t.Fatalf("passive offer lost root refusal: %v", err)
	}
	if err = installation.Resume(ctx, s, deps.Executable, deps); !errors.Is(err, deviceclient.ErrConflict) || c.changed != 0 {
		t.Fatalf("profile redirected %d %v", c.changed, err)
	}
	if !prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("lost native root mismatch during restoration: %v", err)
	}
	if changed, _ := installation.RootFailure(errors.Join(err, prooferr.ErrUncertainDurability)); changed {
		t.Fatal("uncertain observation reported a confirmed root change")
	}
	if _, err = installation.Inspect(ctx, s.Root, "", deps.Executable, deps); !prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch) || c.changed != 0 {
		t.Fatalf("preflight missed root mismatch: %v", err)
	}
}

func TestServiceStartReportsPendingUpgradeBeforeManagerMutation(t *testing.T) {
	ctx, client, deps := manualFixture(t)
	service := &servicefixture.Manager{}
	deps.Services = servicefixture.Factory{Service: service}
	root := client.Local.DelegateRoot
	change := activation.Change{Operation: "upgrade-v1:0123456789abcdef0123456789abcdef", Phase: activation.Preparing, Installation: activation.Installation{Bin: t.TempDir(), Channel: "shell"}, Roots: []string{root}, Target: t.TempDir(), Plan: []byte("{}")}
	if err := activation.WithLease(ctx, func(l *activation.Lease) error { return l.Save(activation.State{Schema: 1, Change: &change}) }); err != nil {
		t.Fatal(err)
	}
	var out, diagnostic bytes.Buffer
	exit := gatewaycommand.Run(ctx, input.Arguments{Action: "service", ServiceAction: "start"}, root, true, &out, &diagnostic, deps)
	var response reply.Response
	if err := json.Unmarshal(out.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if exit != 3 || response.Failure != "installation_upgrade_pending" || response.NextAction != "inspect_upgrade_status" || len(service.Calls) != 0 {
		t.Fatalf("start was not blocked: %d %+v calls %v", exit, response, service.Calls)
	}
}
