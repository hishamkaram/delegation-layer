package healthy

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/connector"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/nativeprofile"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativepair"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func FreshMaintenancePreservesHealthyNativeGeneration(t *testing.T) {
	client, daemon := nativepair.Require(t)
	f := nativecli.New(t, client, daemon, filepath.Join("..", ".."))
	f.Build(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	f.EnsureOwner(t, ctx)
	t.Cleanup(func() {
		cleanup, cleanupCancel := context.WithTimeout(context.WithoutCancel(t.Context()), hanglimit.Duration)
		defer cleanupCancel()
		if err := f.RememberServingOwner(cleanup); err != nil {
			t.Error(err)
		}
		f.CloseQuietDrain(t)
	})
	active, binding := f.ExecutionTarget(t, ctx), f.Binding(t)
	before := gatewayInspectionPrivateRecordSnapshot(t, f)
	profile := nativeprofile.New(t, ctx, f.Root(), f.Base(), f.Bin())
	services := connector.New(profile.Directory())
	response := gatewayupgrade.Run(t, ctx, f, profile, services, "", true)
	if response.Upgrade.Phase != "complete" || response.Upgrade.Supervisor != (nativeupgrade.NativeTransition{}) || !profile.Updated() || !profile.Migrated() {
		t.Fatalf("fresh ordinary maintenance invented a private upgrade: %+v", response.Upgrade)
	}
	if err := f.RememberServingOwner(ctx); err != nil {
		t.Fatal(err)
	}
	if same, err := processidentity.SameProcess(active, f.ExecutionTarget(t, ctx)); err != nil || !same {
		t.Fatalf("healthy ordinary maintenance started another daemon: same=%t err=%v", same, err)
	}
	if f.Binding(t) != binding || !bytes.Equal(before, gatewayInspectionPrivateRecordSnapshot(t, f)) {
		t.Fatal("fresh maintenance rewrote private target/history or accepted a new A")
	}
	services.AssertHandoff(t, profile.OriginalExecutable(), profile.Selected())
}

func gatewayInspectionPrivateRecordSnapshot(t *testing.T, f *nativecli.Fixture) []byte {
	t.Helper()
	var snapshot bytes.Buffer
	for _, name := range []string{"bootstrap.pending", "migration.json", "migration-history.json", "supervisor.identity.json", "daemon.identity.json"} {
		data, err := os.ReadFile(filepath.Join(f.Root(), ".supervisor", name))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		snapshot.WriteString(name)
		snapshot.WriteByte(0)
		snapshot.Write(data)
		snapshot.WriteByte(0)
	}
	return snapshot.Bytes()
}
