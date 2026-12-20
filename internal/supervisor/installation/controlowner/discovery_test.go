package controlowner

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/installationfixture"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
)

func TestControlOwnerSelectionPreservesExplicitMissingAndInvalidRoles(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-installed-runner")
	if got := DiscoverControlOwnerExecutable(missing); got != missing {
		t.Fatalf("missing explicit role became optional: %q", got)
	}
	invalid := filepath.Join(t.TempDir(), "invalid-installed-runner")
	if err := os.Mkdir(invalid, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := DiscoverControlOwnerExecutable(invalid); got != invalid {
		t.Fatalf("invalid explicit role became optional: %q", got)
	}
}

func TestControlOwnerSelectionUsesLoadedRoleAndRefusesHistoricalCopy(t *testing.T) {
	directory := fixturepaths.CanonicalPath(t, t.TempDir())
	self := filepath.Join(directory, "differently-named-current-worker")
	installationfixture.SelectionExecutable(t, self)
	managed := &debug.BuildInfo{Path: "github.com/hishamkaram/delegation-layer/cmd/delegate-run"}
	if got := discoverControlOwnerForImage(self, managed); got != self {
		t.Fatalf("loaded managed role not selected: %q", got)
	}
	old := filepath.Join(t.TempDir(), ".supervisor", "delegate-run-"+strings.Repeat("a", 64))
	installationfixture.SelectionExecutable(t, old)
	if got := discoverControlOwnerForImage(old, managed); got != "" {
		t.Fatalf("old copy selected for new command: %q", got)
	}
}

func TestControlOwnerOptionalDiscoveryDistinguishesAbsenceFromInvalidMetadata(t *testing.T) {
	directory := t.TempDir()
	self := filepath.Join(directory, "delegate")
	if got := discoverControlOwnerForImage(self, nil); got != "" {
		t.Fatalf("absent optional role selected: %q", got)
	}
	candidate := filepath.Join(directory, "delegate-run")
	if err := os.Mkdir(candidate, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := discoverControlOwnerForImage(self, nil); got != candidate {
		t.Fatalf("invalid metadata collapsed to absence: %q", got)
	}
}
