package staged_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/installation/internal/staged"
)

func create(t *testing.T, link bool) (*staged.Entry, string) {
	t.Helper()
	dir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := dir.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	var s *staged.Entry
	if link {
		s, err = staged.Symlink(dir, filepath.Join(t.TempDir(), "absolute"))
	} else {
		var f *os.File
		f, s, err = staged.Create(dir, "temp")
		if err == nil {
			err = f.Close()
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := s.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	path, err := s.Path()
	if err != nil {
		t.Fatal(err)
	}
	return s, path
}

func TestRejectReplacedStageBeforeUseAndCleanup(t *testing.T) {
	for _, kind := range []string{"file", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			s, path := create(t, kind == "symlink")
			if err := os.Rename(path, path+"-original"); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			_, lookup := s.Path()
			link, rename, remove := s.Link("linked"), s.Rename("selected"), s.Cleanup()
			if lookup == nil || link == nil || rename == nil || remove == nil {
				t.Fatalf("accepted a different object: %v %v %v %v", lookup, link, rename, remove)
			}
			verifyReplacement(t, path)
		})
	}
}

func TestSuccessfulRenameRelinquishesOldNameBeforeBarrier(t *testing.T) {
	for _, kind := range []string{"file", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			s, path := create(t, kind == "symlink")
			if err := s.Rename("selected"); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := s.Cleanup(); err != nil {
				t.Fatal(err)
			}
			verifyReplacement(t, path)
			info, err := os.Lstat(filepath.Join(filepath.Dir(path), "selected"))
			if err != nil || (info.Mode()&os.ModeSymlink != 0) != (kind == "symlink") {
				t.Fatalf("lost publication: %v %v", info, err)
			}
		})
	}
}

func verifyReplacement(t *testing.T, path string) {
	t.Helper()
	if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
		t.Fatalf("lost replacement: %q %v", data, err)
	}
}

func TestLaunchPathNamesThePinnedFile(t *testing.T) {
	// Enter the fixture before resolving its name. The test runner's own
	// temporary directory can be relative or contain a symlink and "..".
	t.Chdir(t.TempDir())
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	base, err := filepath.EvalSymlinks(wd)
	if err != nil {
		t.Fatal(err)
	}
	actual := filepath.Join(base, "volume")
	child := filepath.Join(actual, "child")
	if err := os.MkdirAll(child, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "link")
	if err := os.Symlink(child, alias); err != nil {
		t.Fatal(err)
	}
	// Preserve the literal parent component so the kernel follows link first.
	for _, path := range []string{actual, alias + string(os.PathSeparator) + "..", "volume"} {
		verifyLaunchPath(t, path, actual)
	}
	t.Chdir(alias)
	verifyLaunchPath(t, "..", actual)
}

func verifyLaunchPath(t *testing.T, path, actual string) {
	t.Helper()
	dir, err := os.OpenRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := dir.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	writer, entry, err := staged.Create(dir, "launch.plist")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cleanupErr := entry.Cleanup(); cleanupErr != nil {
			t.Error(cleanupErr)
		}
	}()
	original, statErr := writer.Stat()
	if closeErr := writer.Close(); statErr != nil || closeErr != nil {
		t.Fatal(statErr, closeErr)
	}
	if _, err = os.Lstat(filepath.Join(actual, "launch.plist")); err != nil {
		t.Fatal(err)
	}
	delivered, err := entry.Path()
	if err != nil {
		t.Fatal(err)
	}
	// launchctl runs outside the submitting process's working directory.
	if !filepath.IsAbs(delivered) {
		t.Fatalf("launch path depends on caller working directory: %q", delivered)
	}
	seen, err := os.Lstat(delivered)
	if err != nil || !os.SameFile(seen, original) {
		t.Fatalf("launch path %s lost staged identity: %v", delivered, err)
	}
}
