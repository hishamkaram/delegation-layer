package placement_test

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/lifetime/internal/placementfixture"
	lifetimeplacement "github.com/hishamkaram/delegation-layer/internal/task/lifetime/placement"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestLifetimeCustodyPlacementValidationIsShapeOnly(t *testing.T) {
	if err := lifetimeplacement.ValidateLifetimeCustodyPlacement(placementfixture.Valid()); err != nil {
		t.Fatalf("valid placement rejected: %v", err)
	}
	missing := t.TempDir() + string(os.PathSeparator) + "never-created"
	placement := placementfixture.Valid()
	placement.PoolRoot = missing
	if err := lifetimeplacement.ValidateLifetimeCustodyPlacement(placement); err != nil {
		t.Fatalf("nonexistent pool root rejected: %v", err)
	}
	if _, err := os.Lstat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("validation touched the filesystem: %v", err)
	}
	if err := lifetimeplacement.ValidateLifetimeCustodyPlacement(nil); err == nil {
		t.Fatal("nil placement accepted")
	}
}

func TestLifetimeCustodyPlacementValidationRefusals(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mutate  func(*lifetimeplacement.LifetimeCustodyPlacement)
		wantErr error
	}{
		{"version zero", func(p *lifetimeplacement.LifetimeCustodyPlacement) { p.Version = 0 }, taskfault.ErrUnsupportedSchema},
		{"version two", func(p *lifetimeplacement.LifetimeCustodyPlacement) { p.Version = 2 }, taskfault.ErrUnsupportedSchema},
		{"version negative", func(p *lifetimeplacement.LifetimeCustodyPlacement) { p.Version = -1 }, taskfault.ErrUnsupportedSchema},
		{"empty root", func(p *lifetimeplacement.LifetimeCustodyPlacement) { p.PoolRoot = "" }, taskfault.ErrIdentityMismatch},
		{"blank root", func(p *lifetimeplacement.LifetimeCustodyPlacement) { p.PoolRoot = "  " }, taskfault.ErrIdentityMismatch},
		{"relative root", func(p *lifetimeplacement.LifetimeCustodyPlacement) { p.PoolRoot = "pool/root" }, taskfault.ErrIdentityMismatch},
		{"dot root", func(p *lifetimeplacement.LifetimeCustodyPlacement) { p.PoolRoot = "." }, taskfault.ErrIdentityMismatch},
		{"parent element", func(p *lifetimeplacement.LifetimeCustodyPlacement) { p.PoolRoot = "/var/lib/../pool" }, taskfault.ErrIdentityMismatch},
		{"current element", func(p *lifetimeplacement.LifetimeCustodyPlacement) { p.PoolRoot = "/var/./pool" }, taskfault.ErrIdentityMismatch},
		{"trailing separator", func(p *lifetimeplacement.LifetimeCustodyPlacement) { p.PoolRoot = "/var/lib/pool/" }, taskfault.ErrIdentityMismatch},
		{"doubled separator", func(p *lifetimeplacement.LifetimeCustodyPlacement) { p.PoolRoot = "/var//pool" }, taskfault.ErrIdentityMismatch},
		{"NUL in root", func(p *lifetimeplacement.LifetimeCustodyPlacement) { p.PoolRoot = "/var/pool\x00x" }, taskfault.ErrIdentityMismatch},
		{"empty id", func(p *lifetimeplacement.LifetimeCustodyPlacement) { p.PoolID = "" }, nil},
		{"short id", func(p *lifetimeplacement.LifetimeCustodyPlacement) { p.PoolID = strings.Repeat("a", 63) }, nil},
		{"long id", func(p *lifetimeplacement.LifetimeCustodyPlacement) { p.PoolID = strings.Repeat("a", 65) }, nil},
		{"uppercase id", func(p *lifetimeplacement.LifetimeCustodyPlacement) { p.PoolID = strings.Repeat("A", 64) }, nil},
		{"nonhex id", func(p *lifetimeplacement.LifetimeCustodyPlacement) { p.PoolID = strings.Repeat("g", 64) }, nil},
		{"newline id", func(p *lifetimeplacement.LifetimeCustodyPlacement) { p.PoolID = strings.Repeat("a", 64) + "\n" }, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			placement := placementfixture.Valid()
			tc.mutate(placement)
			err := lifetimeplacement.ValidateLifetimeCustodyPlacement(placement)
			if err == nil {
				t.Fatal("invalid placement accepted")
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}
