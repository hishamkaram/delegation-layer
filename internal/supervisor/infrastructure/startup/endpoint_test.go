package startup_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/instancefile"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func TestOwnerEndpointCanonicalSequencePaths(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "state")
	for _, tc := range []struct {
		sequence uint64
		leaf     string
	}{
		{1, "0000000000001"}, {2, "0000000000002"}, {10, "000000000000a"}, {417, "00000000000bl"}, {0x0102030405060708, "00jv30clup820"}, {^uint64(0), "3w5e11264sgsf"},
	} {
		want := filepath.Join(root, tc.leaf)
		if got := infrastartup.OwnerEndpointPath(root, tc.sequence); got != want {
			t.Fatalf("sequence %d path = %q, want %q", tc.sequence, got, want)
		}
		if len(tc.leaf) != 13 || infrastartup.OwnerEndpointPathBytes(root) != len(want) {
			t.Fatal("endpoint width changed")
		}
	}
	unicodeRoot := filepath.Join(root, "家", "δοκιμή")
	want := filepath.Join(unicodeRoot, "0000000000001")
	if infrastartup.OwnerEndpointPath(unicodeRoot, 1) != want || infrastartup.OwnerEndpointPathBytes(unicodeRoot) != len(want) || len(want) != len(unicodeRoot)+14 {
		t.Fatal("multibyte root byte budget changed")
	}
	if infrastartup.OwnerEndpointPathBytes(root) != len(infrastartup.OwnerEndpointPath(root, ^uint64(0))) || infrastartup.OwnerEndpointPathBytes(unicodeRoot) != len(infrastartup.OwnerEndpointPath(unicodeRoot, ^uint64(0))) {
		t.Fatal("preflight byte budget does not cover maximum sequence")
	}
}

func TestOwnerEndpointCaseFoldInjectivity(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "state")
	seen := make(map[string]uint64)
	for _, sequence := range []uint64{1, 417, ^uint64(0)} {
		name := filepath.Base(infrastartup.OwnerEndpointPath(root, sequence))
		folded := strings.ToLower(name)
		if len(name) != 13 || name != folded || strings.Trim(name, "0123456789abcdefghijklmnopqrstuvwxyz") != "" {
			t.Fatalf("noncanonical reserved leaf %q", name)
		}
		if previous, exists := seen[folded]; exists {
			t.Fatalf("casefold aliases sequences %d and %d", previous, sequence)
		}
		seen[folded] = sequence
	}
}

func TestOwnerEndpointNamespaceExcludesFixedRootNames(t *testing.T) {
	// Fixed/lazy root entries from taskdir store/control/workspace/infrastructure,
	// scheduler host, and the private-supervisor layout. This is a namespace
	// collision assertion, never an inventory or permission to delete by shape.
	for _, name := range []string{
		"root.json", ".probe", ".maintenance.lock", ".root-admission.lock", instancefile.Name, ".scheduler-host.lock", ".supervisor",
		"tasks", "inspections", "inspection-group", "runner-repair", "workspaces", "workspace-registry", "workspace-operations", "infrastructure", "scheduler-host",
	} {
		if len(name) == 13 && strings.Trim(name, "0123456789abcdefghijklmnopqrstuvwxyz") == "" {
			t.Fatalf("fixed root name enters reserved endpoint namespace: %s", name)
		}
	}
}
