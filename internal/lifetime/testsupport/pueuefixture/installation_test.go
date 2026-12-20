//go:build linux || darwin

package pueuefixture

import (
	"os"
	"path/filepath"
	"testing"
)

// The contributor installer verifies its distribution archive before supplying
// this role. Selection checks metadata; the native case checks required CLI and
// descriptor behavior. Neither step hashes installed program contents.
func TestShutdownLeaseInstalledFixtureSelection(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(base, "pueue")
	if err := os.WriteFile(installed, []byte("owned fixture source\n"), 0o111); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(installed, alias); err != nil {
		t.Fatal(err)
	}
	for _, selected := range []string{installed, alias} {
		actual, err := shutdownLeaseBinaryPath(selected)
		if err != nil || actual != installed {
			t.Fatalf("installed role selection=%q error=%v", actual, err)
		}
	}
	for _, selected := range []string{"pueue", base, filepath.Join(base, "missing")} {
		if _, err := shutdownLeaseBinaryPath(selected); err == nil {
			t.Fatalf("invalid installed role accepted: %q", selected)
		}
	}
	if err := os.Chmod(installed, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := shutdownLeaseBinaryPath(installed); err == nil {
		t.Fatal("nonexecutable installed role accepted")
	}
}
