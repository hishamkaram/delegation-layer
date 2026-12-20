package installation

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	installlayout "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/internal/layout"
	fixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
)

func TestConfiguredSupervisorDoesNotFallBackToPath(t *testing.T) {
	pathDir := t.TempDir()
	for _, name := range []string{"pueue", "pueued"} {
		path := filepath.Join(pathDir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", pathDir)
	for _, missing := range []string{"pueue", "pueued"} {
		t.Run(missing, func(t *testing.T) {
			directory := t.TempDir()
			for _, name := range []string{"pueue", "pueued"} {
				if name != missing {
					fixtureexecutable.WriteExecutable(t, filepath.Join(directory, name), "#!/bin/sh\n")
				}
			}
			lookup := ExecutableLookup{InitialExecutable: filepath.Join(directory, "pueue")}
			if _, _, err := ResolvePrivateSupervisorExecutables(lookup); !errors.Is(err, queueprotocol.ErrConfiguration) {
				t.Fatalf("configured supervisor missing %s fell back to PATH: %v", missing, err)
			}
		})
	}
}

func TestPrivateSupervisorPairDoesNotMixExecutables(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "pueue"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := resolveSupervisorPair(directory); !errors.Is(err, queueprotocol.ErrConfiguration) {
		t.Fatalf("partial supervisor bundle was accepted: %v", err)
	}
}

func TestBundledSupervisorPairResolvesFromHomebrewLibexec(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "Cellar", "delegation-layer", "1.0", "bin")
	libexec := filepath.Join(root, "Cellar", "delegation-layer", "1.0", "libexec")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(libexec, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"pueue", "pueued"} {
		if err := os.WriteFile(filepath.Join(libexec, name), []byte("fixture"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	expectedClient, err := filepath.EvalSymlinks(filepath.Join(libexec, "pueue"))
	if err != nil {
		t.Fatal(err)
	}
	expectedDaemon, err := filepath.EvalSymlinks(filepath.Join(libexec, "pueued"))
	if err != nil {
		t.Fatal(err)
	}

	selectedDirectory := installlayout.SelectBundledSupervisorDirectory(bin, false)
	client, daemon, err := resolveSupervisorPair(selectedDirectory)
	found := selectedDirectory == libexec
	if err != nil || !found || client != expectedClient || daemon != expectedDaemon {
		t.Fatalf("Homebrew libexec pair was not resolved: client=%q daemon=%q found=%t err=%v", client, daemon, found, err)
	}
}
