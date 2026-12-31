package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/viewing"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
)

func TestShowingATaskNeverTouchesTheInstallation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	base, err := activation.Directory()
	if err != nil {
		t.Fatal(err)
	}
	attach := []string{"attach", strings.Repeat("a", 32)}
	bootstrap := []string{"--npm-bootstrap", filepath.Join(base, "npm", "bin"), "/example/source", "/example/node", "/missing/archive", strings.Repeat("a", 64), "--"}
	for name, args := range map[string][]string{"installed": attach, "first npm use": append(bootstrap, attach...)} {
		var out, diag bytes.Buffer
		if code := run(args, &out, &diag); code != 2 || out.Len() != 0 || !strings.Contains(diag.String(), "add --json") {
			t.Fatalf("%s: %d %q %q", name, code, out.String(), diag.String())
		}
		if _, err = os.Stat(base); !os.IsNotExist(err) {
			t.Fatalf("%s touched the installation: %v", name, err)
		}
	}
}

func TestStartingATaskNeedsAReadableInstallation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	development := thisRelease()
	if err := development.mayStart(t.TempDir()); err != nil {
		t.Fatalf("a development build is refused: %v", err)
	}
	base, err := activation.Directory()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(base, "activation.json")
	if err = os.WriteFile(installed, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = development.mayStart(t.TempDir()); err == nil {
		t.Fatal("an unreadable installation record is no refusal")
	}
	// What was unknown at the start stays unknown, also if it can be read later.
	unknown := thisRelease()
	if err = os.Remove(installed); err != nil {
		t.Fatal(err)
	}
	if err = unknown.mayStart(t.TempDir()); err == nil {
		t.Fatal("a process of an unknown installation may start a task")
	}
}

// A screen can stay open while an update selects another release.
func TestAnUpdateWhileTheScreenIsOpenStopsNewTasks(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	base, err := activation.Directory()
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		t.Fatal(err)
	}
	bin, root := filepath.Join(base, "npm", "bin"), filepath.Join(home, "root")
	choose := func(executable string) {
		t.Helper()
		if removeErr := os.RemoveAll(bin); removeErr != nil {
			t.Fatal(removeErr)
		}
		if linkErr := errors.Join(os.MkdirAll(bin, 0o700), os.Symlink(executable, filepath.Join(bin, "delegate"))); linkErr != nil {
			t.Fatal(linkErr)
		}
	}
	newer := filepath.Join(home, "newer")
	if err = os.WriteFile(newer, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	choose(self)
	bound := activation.Binding{Root: root, Installation: activation.Installation{Channel: "npm", Source: "/example/source", Bin: bin}}
	if err = activation.WithLease(t.Context(), func(l *activation.Lease) error {
		return l.Save(activation.State{Schema: 1, Bindings: []activation.Binding{bound}})
	}); err != nil {
		t.Fatal(err)
	}
	running := thisRelease()
	if running.unknown != nil || running.own.Installation != bound.Installation {
		t.Fatalf("%+v", running)
	}
	if err = running.mayStart(root); err != nil {
		t.Fatalf("the selected release is refused: %v", err)
	}
	choose(newer)
	if err = running.mayStart(root); !errors.Is(err, viewing.ErrUnselected) {
		t.Fatalf("the earlier release may start a task: %v", err)
	}
}
