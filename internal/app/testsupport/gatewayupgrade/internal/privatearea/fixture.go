package privatearea

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli"
)

func Seed(t *testing.T, f *nativecli.Fixture, kind string) {
	t.Helper()
	private := filepath.Join(f.Root(), ".supervisor")
	switch kind {
	case "absent":
		return
	case "malformed_journal":
		if err := os.Mkdir(private, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(private, "bootstrap.pending"), []byte("{invalid retained bootstrap"), 0o600); err != nil {
			t.Fatal(err)
		}
	case "wrong_type":
		if err := os.WriteFile(private, []byte("private directory type fault"), 0o600); err != nil {
			t.Fatal(err)
		}
	case "symlink":
		if err := os.Symlink(filepath.Join(f.Base(), "home"), private); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("unknown private-state fixture")
	}
}

type Entry struct {
	mode fs.FileMode
	data string
}

func Snapshot(t *testing.T, root string) map[string]Entry {
	t.Helper()
	entries := make(map[string]Entry)
	private := filepath.Join(root, ".supervisor")
	err := filepath.WalkDir(private, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path == private && errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		value := Entry{mode: info.Mode()}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			value.data, err = os.Readlink(path)
		case info.Mode().IsRegular() && info.Mode().Perm()&0o111 == 0:
			var data []byte
			data, err = os.ReadFile(path)
			value.data = string(data)
		case info.IsDir(), info.Mode()&os.ModeSocket != 0:
		default:
			return os.ErrInvalid
		}
		entries[path] = value
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}
