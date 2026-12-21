// Package testsupport reconstructs legacy custody views for tests.
package testsupport

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeplacement "github.com/hishamkaram/delegation-layer/internal/task/lifetime/placement"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec/legacypool"
)

// ContractPlacement describes a fixed pool without creating it.
func ContractPlacement(fill string) *lifetimeplacement.LifetimeCustodyPlacement {
	return &lifetimeplacement.LifetimeCustodyPlacement{
		Version:  lifetimeplacement.LifetimeCustodyPlacementVersion,
		PoolRoot: "/var/lib/delegate/pool",
		PoolID:   strings.Repeat(fill, 64),
	}
}

// NewPlacement reconstructs a legacy pool, without retaining its
// retired creation protocol in production just to prepare cleanup fixtures.
func NewPlacement(t *testing.T) *lifetimeplacement.LifetimeCustodyPlacement {
	t.Helper()
	root := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "pool")
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	id := hex.EncodeToString(nonce[:])
	WritePool(t, root, id)
	return &lifetimeplacement.LifetimeCustodyPlacement{Version: lifetimeplacement.LifetimeCustodyPlacementVersion, PoolRoot: root, PoolID: id}
}

// WritePool creates a legacy pool with the given identity.
func WritePool(t *testing.T, root, id string) {
	t.Helper()
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := []byte(`{"version":1,"pool_id":"` + id + `"}`)
	if err := os.WriteFile(filepath.Join(root, ".identity"), marker, 0o600); err != nil {
		t.Fatal(err)
	}
}

// owner reconstructs the legacy on-disk layout independently of the resolver
// under test. That way a wrong binding cannot also move the expected view.
func owner(t *testing.T, registration *lifetimerecord.LifetimeRegistrationRecord) (*legacypool.Pool, legacypool.Namespace) {
	t.Helper()
	placement := registration.CustodyPlacement
	if placement == nil {
		t.Fatal("legacy view fixture requires a recorded placement")
	}
	pool, err := legacypool.NewPoolWithIdentity(placement.PoolRoot, placement.PoolID)
	if err != nil {
		t.Fatal(err)
	}
	namespace, err := legacypool.NewNamespace(strings.Join([]string{registration.RootID, registration.OwnerKind, registration.TaskID}, "-"))
	if err != nil {
		t.Fatal(err)
	}
	return pool, namespace
}

// BindView reconstructs an old retained view. New workers never
// create one; only the canonical closed owner may remove this legacy state.
func BindView(t *testing.T, registration *lifetimerecord.LifetimeRegistrationRecord) {
	t.Helper()
	pool, namespace := owner(t, registration)
	view := filepath.Join(pool.Root(), "views", namespace.String(), "delegation-layer-verified-fixture")
	if err := os.MkdirAll(view, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(view, "entrypoint"), []byte("legacy captured bytes"), 0o500); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(view, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, statErr := os.Lstat(pool.Root()); errors.Is(statErr, os.ErrNotExist) {
			return
		}
		if releaseErr := pool.ReleaseOwner(context.Background(), namespace); releaseErr != nil {
			t.Errorf("release test custody: %v", releaseErr)
		}
	})
}

// MovePool moves the recorded pool away, so its root is missing,
// and returns the restore step; cleanup restores it if the test did not.
func MovePool(t *testing.T, placement *lifetimeplacement.LifetimeCustodyPlacement) func() {
	t.Helper()
	moved := placement.PoolRoot + ".moved"
	if err := os.Rename(placement.PoolRoot, moved); err != nil {
		t.Fatal(err)
	}
	restored := false
	restore := func() {
		if restored {
			return
		}
		restored = true
		if err := os.Rename(moved, placement.PoolRoot); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(restore)
	return restore
}

// Pending observes the recorded owner's witness read-only.
func Pending(t *testing.T, registration *lifetimerecord.LifetimeRegistrationRecord) bool {
	t.Helper()
	pool, namespace := owner(t, registration)
	pending, err := pool.ReleasePending(namespace)
	if err != nil {
		t.Fatal(err)
	}
	return pending
}
