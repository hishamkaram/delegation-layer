package setting

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func newStore(t *testing.T) *taskdir.Store {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return store
}

func TestChoiceIsKeptAndReadingCreatesNothing(t *testing.T) {
	store := newStore(t)
	if saved, err := Load(t.Context(), store); err != nil || !saved.Desktop || saved.Command != nil {
		t.Fatalf("default = %+v, %v", saved, err)
	}
	if _, err := os.Lstat(filepath.Join(store.Root, "alerts")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reading the default created state: %v", err)
	}
	for _, want := range []Setting{{Command: &Command{Executable: "/usr/bin/notify", Timeout: time.Second}}, {Desktop: true}} {
		if _, err := Change(t.Context(), store, func(Setting) (Setting, error) { return want, nil }); err != nil {
			t.Fatal(err)
		}
		saved, err := Load(t.Context(), store)
		if err != nil || saved.Desktop != want.Desktop || (saved.Command == nil) != (want.Command == nil) || saved.Command != nil && *saved.Command != *want.Command {
			t.Fatalf("saved %+v, %v; want %+v", saved, err, want)
		}
	}
}

func TestRefusedChangeKeepsTheSavedChoice(t *testing.T) {
	store := newStore(t)
	if _, err := Change(t.Context(), store, func(Setting) (Setting, error) { return Setting{}, nil }); err != nil {
		t.Fatal(err)
	}
	refusal := errors.New("no")
	for name, change := range map[string]func(Setting) (Setting, error){
		"caller":        func(s Setting) (Setting, error) { return s, refusal },
		"relative path": func(Setting) (Setting, error) { return Setting{Command: &Command{"notify", time.Second}}, nil },
		"control path":  func(Setting) (Setting, error) { return Setting{Command: &Command{"/a\nb", time.Second}}, nil },
		"no time":       func(Setting) (Setting, error) { return Setting{Command: &Command{"/notify", 0}}, nil },
		"too long":      func(Setting) (Setting, error) { return Setting{Command: &Command{"/notify", time.Minute + 1}}, nil },
	} {
		if _, err := Change(t.Context(), store, change); !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if saved, err := Load(t.Context(), store); err != nil || saved.Desktop || saved.Command != nil {
		t.Fatalf("saved %+v, %v", saved, err)
	}
}

// A damaged choice must not turn into the default: the person may have chosen off.
func TestDamagedChoiceIsAnError(t *testing.T) {
	store := newStore(t)
	if _, err := Change(t.Context(), store, func(Setting) (Setting, error) { return Setting{}, nil }); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(store.Root, "alerts", "setting.json")
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, damaged := range []string{"{", strings.Replace(string(saved), store.RootID, strings.Repeat("0", 32), 1), strings.Replace(string(saved), `"desktop":false`, `"desktop":false,"command":{"executable":"x","timeout_nanos":1}`, 1)} {
		if damaged == string(saved) {
			t.Fatal("fixture changed nothing")
		}
		if err = os.WriteFile(path, []byte(damaged), 0o600); err != nil {
			t.Fatal(err)
		}
		if choice, loadErr := Load(t.Context(), store); loadErr == nil || choice.Desktop {
			t.Errorf("damaged choice loaded as %+v", choice)
		}
	}
}

// The lock is created before the first choice, so losing it is damage too.
func TestChoiceWithoutItsLockIsAnErrorUntilItIsChangedAgain(t *testing.T) {
	store := newStore(t)
	keep := func(saved Setting) (Setting, error) { return saved, nil }
	if _, err := Change(t.Context(), store, func(Setting) (Setting, error) { return Setting{}, nil }); err != nil {
		t.Fatal(err)
	}
	lock, choice := filepath.Join(store.Root, "alerts", ".operation.lock"), filepath.Join(store.Root, "alerts", "setting.json")
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if saved, err := Load(t.Context(), store); err == nil {
		t.Fatalf("a choice without its lock loaded as %+v", saved)
	}
	if saved, err := Change(t.Context(), store, keep); err != nil || saved.Desktop {
		t.Fatalf("changing it again gave %+v, %v; want the saved choice", saved, err)
	}
	// A first change that stopped before it saved leaves neither file, or only the lock.
	for _, path := range []string{choice, lock} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if saved, err := Load(t.Context(), store); err != nil || !saved.Desktop {
			t.Fatalf("without a saved choice: %+v, %v", saved, err)
		}
	}
}
