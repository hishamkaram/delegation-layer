package rootcontrol

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	probeprogram "github.com/hishamkaram/delegation-layer/internal/app/testsupport/probeinstall/program"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestFreshUpgradeChecksVolumeIdentity(t *testing.T) {
	owner := componentfixture.New(t, componentfixture.Finite)
	store, err := taskdir.InitStore(owner.Root())
	if err != nil {
		t.Fatal(err)
	}
	owner.OwnStore(t, store)
	dir := filepath.Join(owner.Base(), "bundle")
	client, daemon := filepath.Join(dir, "pueue"), filepath.Join(dir, "pueued")
	probeprogram.Pair(t, store.RootID, client, daemon)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if _, err = owner.BindPrivate(ctx, client, daemon, pueue.Options{ObservationTimeout: 10 * time.Second, WaitForPendingClose: true}); err != nil {
		t.Fatal(err)
	}
	r := Runtime{Registry: predicate.Default()}
	sub, err := r.Inspect(ctx, store.Root, dir)
	if err != nil || sub.Token == "" {
		t.Fatalf("missing binding: %v", err)
	}
	data := foreignOrigin(t, ctx, owner.Base())
	file := filepath.Join(store.Root, "upgrade-origin.json")
	if err = os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Inspect(ctx, store.Root, dir); !prooferr.DecisionIs(err, ErrRootChanged) || errors.Is(err, ErrBlocked) {
		t.Fatalf("foreign volume evidence misclassified: %v", err)
	}
	if err = os.WriteFile(file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Inspect(ctx, store.Root, dir); err == nil || prooferr.DecisionIs(err, ErrRootChanged) || errors.Is(err, ErrBlocked) {
		t.Fatalf("unreadable evidence is not proof of replacement: %v", err)
	}
}

func foreignOrigin(t *testing.T, ctx context.Context, base string) []byte {
	t.Helper()
	other, err := taskdir.InitStoreWithPredicatesContext(ctx, filepath.Join(base, "other"), predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := other.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	token, err := other.RootTokenContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = other.PreserveUpgradeOriginContext(ctx, token); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(other.Root, "upgrade-origin.json"))
	if os.IsNotExist(err) {
		t.Skip("requires macOS startup Data volume")
	}
	if err != nil {
		t.Fatal(err)
	}

	return data
}
