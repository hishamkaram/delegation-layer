package repaireditor

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"golang.org/x/sys/unix"
)

func repairEditorTestParent(t *testing.T, path string) *Parent {
	t.Helper()
	parent := filepath.Dir(path)
	var stat unix.Stat_t
	if err := unix.Lstat(parent, &stat); err != nil {
		t.Fatal(err)
	}
	return &Parent{path: parent, identity: identity{Device: uint64(stat.Dev), Inode: stat.Ino}}
}

func repairEditorTestTree(t *testing.T) (string, string) {
	t.Helper()
	return repairEditorTestTreeIn(t, testsupport.CanonicalTemp(t))
}

func repairEditorTestTreeIn(t *testing.T, parent string) (string, string) {
	t.Helper()
	base := filepath.Join(parent, "quote' ! café")
	if err := os.Mkdir(base, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(base, "7"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "7", "command")
	if err := os.WriteFile(path, []byte("old command"), 0o644); err != nil {
		t.Fatal(err)
	}
	return base, path
}

func TestRepairCommandNarrowsNativeUmaskEntries(t *testing.T) {
	base, path := repairEditorTestTree(t)
	if err := os.Chmod(filepath.Dir(path), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o664); err != nil {
		t.Fatal(err)
	}
	if err := replaceRepairCommand(base, "7", "old command", "replacement", *repairEditorTestParent(t, base)); err != nil {
		t.Fatal(err)
	}
	for selected, expectedMode := range map[string]os.FileMode{filepath.Dir(path): 0o700, path: 0o600} {
		info, err := os.Stat(selected)
		if err != nil || info.Mode().Perm() != expectedMode {
			t.Fatalf("native entry was not narrowed before I/O: %v %v", info, err)
		}
	}
}

func TestRepairCommandRejectsMismatchAndUnsafeEntries(t *testing.T) {
	for _, scenario := range []string{"mismatch", "symlink-command", "symlink-task", "symlink-root", "hardlink", "special-command", "special-task", "public-parent"} {
		t.Run(scenario, func(t *testing.T) {
			base, path := repairEditorTestTree(t)
			applyUnsafeRepairEntry(t, scenario, base, path)
			if err := replaceRepairCommand(base, "7", "old command", "replacement", *repairEditorTestParent(t, base)); err == nil {
				t.Fatal("unsafe or changed native editor input accepted")
			}
			if scenario == "mismatch" {
				if content, err := os.ReadFile(path); err != nil || string(content) != "changed command" {
					t.Fatalf("comparison failure changed native command: %q %v", content, err)
				}
			}
		})
	}
}

func applyUnsafeRepairEntry(t *testing.T, scenario, base, path string) {
	t.Helper()
	switch scenario {
	case "mismatch":
		if err := os.WriteFile(path, []byte("changed command"), 0o600); err != nil {
			t.Fatal(err)
		}
	case "symlink-command", "symlink-task", "symlink-root":
		selected := path
		switch scenario {
		case "symlink-task":
			selected = filepath.Dir(path)
		case "symlink-root":
			selected = base
		}
		if err := os.Rename(selected, selected+"-target"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(selected+"-target", selected); err != nil {
			t.Fatal(err)
		}
	case "hardlink":
		if err := os.Link(path, path+"-other"); err != nil {
			t.Fatal(err)
		}
	case "special-command", "special-task", "public-parent":
		selected, mode := path, os.FileMode(0o600)|os.ModeSetuid
		switch scenario {
		case "special-task":
			selected, mode = filepath.Dir(path), 0o700|os.ModeSticky
		case "public-parent":
			selected, mode = filepath.Dir(base), 0o755
		}
		if err := os.Chmod(selected, mode); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRepairParentRejectsReplacedNativeDirectory(t *testing.T) {
	store := rootfixture.Store(t, testsupport.CanonicalTemp(t))
	path := rootfixture.SupervisorDirectory(t, store)
	parent, err := Pin(store.Root)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(path, path+"-original"); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = replaceRepairCommand(filepath.Join(parent.path, "repair"), "task", "old", "new", parent); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("same-path replacement acquired repair authority: %v", err)
	}
}

func TestRepairActuatorOverridesHostileTemp(t *testing.T) {
	store := rootfixture.Store(t, testsupport.CanonicalTemp(t))
	rootfixture.SupervisorDirectory(t, store)
	parent, err := Pin(store.Root)
	if err != nil {
		t.Fatal(err)
	}
	original := []string{"TMPDIR=/unavailable/hostile-temp", repairParentEnv + "=unsafe"}
	derived := repairActuatorEnvironment(original, &parent)
	if original[0] != "TMPDIR=/unavailable/hostile-temp" || original[1] != repairParentEnv+"=unsafe" ||
		slices.Contains(derived, original[0]) || slices.Contains(derived, original[1]) {
		t.Fatal("repair environment did not derive the private native parent immutably")
	}
	for _, key := range []string{"TMPDIR", repairParentEnv} {
		if !slices.Contains(derived, key+"="+parent.path) || pathcontext.Value(derived, key) != parent.path {
			t.Errorf("effective %s does not select the private native parent", key)
		}
	}
}
