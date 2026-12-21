package restorearchive

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/configpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/managedconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestPrivateRestoreNativeModesAllowEveryReadWriteSubset(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "state-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := file.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	for mode := os.FileMode(0); mode <= 0o666; mode++ {
		if mode&0o111 != 0 {
			continue
		}
		if err = file.Chmod(mode); err != nil {
			t.Fatal(err)
		}
		if _, err = privateRestoreFileSource(file, false); err != nil {
			t.Fatalf("native umask mode %#o refused: %v", mode, err)
		}
	}
}

func TestPrivateRestoreCloseCollectsEveryOwnedDescriptor(t *testing.T) {
	files := openTestArchive(t)
	state, config := files.state, files.config
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	err := files.Close()
	*files = Archive{}
	if !errors.Is(err, os.ErrClosed) {
		t.Fatalf("close failure discarded: %v", err)
	}
	if _, statErr := config.Stat(); !errors.Is(statErr, os.ErrClosed) {
		t.Fatalf("later descriptor leaked after first close fault: %v", statErr)
	}
}

// Use the production acquisition path with an explicit resolved selection.
// Generation validation belongs to the control tests.
func openTestArchive(t *testing.T) *Archive {
	t.Helper()
	store := rootfixture.Store(t, testsupport.CanonicalTemp(t))
	base := rootfixture.SupervisorDirectory(t, store)
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(base, "data")
	if err = os.Mkdir(data, 0o700); err != nil {
		t.Fatal(err)
	}
	resolution := testsupport.FixedResolution()
	source, err := managedconfig.ForResolution(base, resolution, "")
	if err != nil {
		t.Fatal(err)
	}
	config := []byte(source)
	resolved, err := configpath.Private(config, base, resolution)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := resolved.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(base, "pueue.yml"), config, 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(data, "state.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	binding := supervisorref.SupervisorRef{ConfigDigest: taskdigest.ComputeSHA256(config), ResolvedConfigSHA256: digest, Endpoint: resolved.Endpoint()}
	files, err := Open(t.Context(), pin, binding, resolution)
	t.Cleanup(func() {
		if closeErr := files.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if files.state == nil || files.config == nil {
		t.Fatal("restore selection did not retain the state and config files")
	}
	return &files
}
