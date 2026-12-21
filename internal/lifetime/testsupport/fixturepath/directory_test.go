package fixturepath

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRetainedRequiresPositiveJoin(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	for _, joined := range []bool{false, true} {
		name := "unresolved"
		if joined {
			name = "joined"
		}
		var path string
		t.Run(name, func(t *testing.T) {
			dir, permitRemoval := Retained(t, "held-")
			path = dir.Path()
			if err := dir.Write("marker", []byte("keep")); err != nil {
				t.Fatal(err)
			}
			if joined {
				t.Cleanup(permitRemoval)
			}
		})
		if joined {
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("joined directory still present: %v", err)
			}
		} else if data, err := os.ReadFile(filepath.Join(path, "marker")); err != nil || string(data) != "keep" {
			t.Fatalf("unresolved directory lost: %q, %v", data, err)
		}
	}
}

func TestPinPrivateReservation(t *testing.T) {
	for _, action := range []string{"restore", "replace"} {
		t.Run(action, func(t *testing.T) {
			checkPrivateReservation(t, action)
		})
	}
}

func checkPrivateReservation(t *testing.T, action string) {
	t.Helper()
	dir, err := reserve(t.TempDir(), "mode-")
	t.Cleanup(func() {
		if closeErr := dir.Finish(false); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if action == "replace" {
		replaceEmptyReservation(t, dir.Path())
	} else {
		restrictOwnerWrite(t, dir)
	}
	if pinErr := dir.pin(); (pinErr != nil) != (action == "replace") {
		t.Fatalf("pin %s: %v", action, pinErr)
	}
	want := os.FileMode(0o700)
	if action == "replace" {
		want = 0o500
	}
	got, err := os.Stat(dir.Path())
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode().Perm() != want {
		t.Errorf("%s mode %o, want %o", action, got.Mode().Perm(), want)
	}
}

// Model a mask that removed owner write permission.
func restrictOwnerWrite(t *testing.T, dir *Directory) {
	t.Helper()
	file, err := dir.parent.Open(dir.name)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(file.Chmod(0o500), file.Close()); err != nil {
		t.Fatal(err)
	}
}

func replaceEmptyReservation(t *testing.T, path string) {
	t.Helper()
	if err := os.Rename(path, path+"-original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o500); err != nil {
		t.Fatal(err)
	}
}

func TestFinishUnopenedReservation(t *testing.T) {
	for _, action := range []string{"empty", "occupied", "replace"} {
		t.Run(action, func(t *testing.T) {
			dir, err := reserve(t.TempDir(), "unopened-")
			t.Cleanup(func() { assertReservationCleanup(t, dir, action) })
			if err != nil {
				t.Fatal(err)
			}
			switch action {
			case "replace":
				replaceEmptyReservation(t, dir.Path())
			case "occupied":
				if err := os.WriteFile(filepath.Join(dir.Path(), "preserve"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func assertReservationCleanup(t *testing.T, dir *Directory, action string) {
	t.Helper()
	finishErr := dir.Finish(true)
	if (finishErr != nil) != (action != "empty") {
		t.Errorf("finish %s: %v", action, finishErr)
	}
	_, statErr := os.Lstat(dir.Path())
	if action == "empty" && !errors.Is(statErr, os.ErrNotExist) || action != "empty" && statErr != nil {
		t.Errorf("reservation %s after finish: %v", action, statErr)
	}
}

func TestFinishRejectsReplacedDirectoryOrParent(t *testing.T) {
	for _, replaceParent := range []bool{false, true} {
		name := "directory"
		if replaceParent {
			name = "parent"
		}
		t.Run(name, func(t *testing.T) {
			assertFixtureReplacementRefused(t, replaceParent)
		})
	}
}

func assertFixtureReplacementRefused(t *testing.T, replaceParent bool) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(base, "parent")
	if err = os.Mkdir(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	pin, err := create(parent, "fixture-")
	closed := false
	t.Cleanup(func() {
		if !closed {
			if closeErr := pin.Finish(false); closeErr != nil {
				t.Error(closeErr)
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	marker := replaceFixtureDirectory(t, pin.Path(), replaceParent)
	if err = pin.Write("release", []byte("release")); err == nil {
		t.Error("published release through a replaced directory")
	}
	err = pin.Finish(true)
	closed = true
	if err == nil {
		t.Error("accepted a replaced cleanup root")
	}
	if data, readErr := os.ReadFile(marker); readErr != nil || string(data) != "foreign" {
		t.Errorf("foreign contents lost: %v", readErr)
	}
	if _, statErr := os.Stat(filepath.Join(pin.Path(), "release")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("foreign release marker: %v", statErr)
	}
}

func replaceFixtureDirectory(t *testing.T, path string, replaceParent bool) string {
	t.Helper()
	replaced := path
	if replaceParent {
		replaced = filepath.Dir(path)
	}
	if err := os.Rename(replaced, replaced+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(path, "preserve")
	if err := os.WriteFile(marker, []byte("foreign"), 0o600); err != nil {
		t.Fatal(err)
	}
	return marker
}
