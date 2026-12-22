package reconcile_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
)

// A non-default profile from before installation registration can still
// require historical repair after an upgrade witnessed the supervisor alone.
func TestExplicitHistoricalRepairAfterSupervisorUpgrade(t *testing.T) {
	f := newNativeReconciliationFixture(t)
	profile, before, witness := historicalProfileWithUpgradeOrigin(t, f)
	ctx := t.Context()
	args := input.Arguments{Action: "repair-context", Profile: profile}
	prepared, code := runReconciliation(t, f.root, args, f.dependencies)
	if code != 0 || prepared.RootContext == nil || prepared.NextAction != "confirm_root_context_reconciliation" {
		t.Fatalf("custom profile preparation: exit %d %s %s", code, prepared.Failure, prepared.NextAction)
	}
	if actual, err := f.store.RootTokenContext(ctx); err != nil || actual != before {
		t.Fatalf("prepare changed identity: %v", err)
	}
	args.ConfirmContext = prepared.RootContext.Challenge
	args.OfflineConfirmed = true
	confirmed, code := runReconciliation(t, f.root, args, f.dependencies)
	if code != 0 || !f.sdk.lockObserved || confirmed.NextAction != "run_gateway_doctor" {
		t.Fatalf("custom profile confirmation: exit %d %s %s", code, confirmed.Failure, confirmed.NextAction)
	}
	if actual, err := f.store.RootTokenContext(ctx); err != nil || actual != f.sdk.Local.DelegateRootContext {
		t.Fatalf("lost historical token: %v", err)
	}
	if !bytes.Equal(witness, nativeReconciliationRead(t, filepath.Join(f.root, "upgrade-origin.json"))) {
		t.Fatal("changed supervisor drain identity")
	}
}

func historicalProfileWithUpgradeOrigin(t *testing.T, f *nativeReconciliationFixture) (string, string, []byte) {
	t.Helper()
	profile := filepath.Join(f.base, "custom-profile")
	if err := os.Rename(f.sdk.profile, profile); err != nil {
		t.Fatal(err)
	}
	f.sdk.profile = profile
	ctx := t.Context()
	before, err := f.store.RootTokenContext(ctx)
	if err != nil || before == f.sdk.Local.DelegateRootContext {
		t.Fatalf("expected different device: %v", err)
	}
	if err = f.store.PreserveUpgradeOriginContext(ctx, before); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.root, "upgrade-origin.json")
	if _, err = os.Stat(path); os.IsNotExist(err) {
		t.Skip("requires macOS startup Data volume")
	}
	witness := nativeReconciliationRead(t, path)

	return profile, before, witness
}
