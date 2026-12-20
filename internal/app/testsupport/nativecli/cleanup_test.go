package nativecli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRuntimeRestartCLICleanupRetainsPathsWithoutAuthority(t *testing.T) {
	for _, kind := range []string{"missing base", "missing parent", "foreign parent", "missing root"} {
		t.Run(kind, func(t *testing.T) {
			fixture := runtimeRestartCLICleanupAuthorityFixture(t, kind)
			if err := fixture.cleanup(t.Context()); err == nil {
				t.Fatal("cleanup without complete directory authority succeeded")
			}
			if _, err := os.Stat(fixture.base); err != nil {
				t.Fatalf("cleanup removed a directory without verified authority: %v", err)
			}
		})
	}
}

func TestRuntimeRestartCLICleanupDoesNotCloseTasksThroughReplacedRoot(t *testing.T) {
	fixture := runtimeRestartCLICleanupAuthorityFixture(t, "missing root")
	var err error
	fixture.rootPin, err = os.Open(fixture.root)
	if err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(fixture.base, "original-state")
	if err = os.Rename(fixture.root, original); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(fixture.root, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(fixture.root, "foreign-data")
	if err = os.WriteFile(marker, []byte("preserve"), 0o600); err != nil {
		t.Fatal(err)
	}
	called := false
	fixture.closeTasks = func(context.Context) error {
		called = true
		return nil
	}
	if cleanupErr := fixture.cleanup(t.Context()); cleanupErr == nil || !strings.Contains(cleanupErr.Error(), "directory identity changed") {
		t.Fatalf("replaced root did not stop cleanup at its identity boundary: %v", cleanupErr)
	}
	if called {
		t.Fatal("task cleanup callback ran through a replaced root")
	}
	if contents, readErr := os.ReadFile(marker); readErr != nil || string(contents) != "preserve" {
		t.Fatalf("cleanup altered the replacement root: err=%v", readErr)
	}
	if _, err = os.Stat(original); err != nil {
		t.Fatalf("cleanup removed the pinned original root: %v", err)
	}
}

func runtimeRestartCLICleanupAuthorityFixture(t *testing.T, kind string) *Fixture {
	t.Helper()
	parent := t.TempDir()
	base := filepath.Join(parent, "owned")
	if err := os.Mkdir(base, 0o700); err != nil {
		t.Fatal(err)
	}
	fixture := &Fixture{base: base}
	t.Cleanup(func() {
		if err := fixture.closePins(); err != nil {
			t.Error(err)
		}
	})
	var err error
	if kind != "missing base" {
		fixture.basePin, err = os.Open(base)
		if err != nil {
			t.Fatal(err)
		}
	}
	if kind != "missing parent" {
		if kind == "foreign parent" {
			parent = t.TempDir()
		}
		fixture.parentInfo, err = os.Stat(parent)
		if err != nil {
			t.Fatal(err)
		}
	}
	if kind == "missing root" {
		fixture.root = filepath.Join(base, "state")
		if err = os.Mkdir(fixture.root, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return fixture
}
