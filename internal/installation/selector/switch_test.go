package selector_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/selector"
)

func TestOnlyGrantCanSwitchAnIntactRelease(t *testing.T) {
	for _, channel := range []string{"shell", "npm", "homebrew"} {
		t.Run(channel, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			d, baseErr := activation.Directory()
			if baseErr != nil {
				t.Fatal(baseErr)
			}
			i := activation.Installation{Channel: channel, Bin: filepath.Join(d, channel, "bin"), Source: filepath.Join(home, "launcher")}
			if channel == "shell" {
				i.Bin = filepath.Join(home, "bin")
				i.Source = ""
			}
			root := filepath.Join(home, "root")
			err := activation.WithLease(t.Context(), func(l *activation.Lease) error {
				return exercise(t, l, i, root)
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func exercise(t *testing.T, l *activation.Lease, i activation.Installation, root string) error {
	parent, err := selector.Prepare(i)
	if err != nil {
		return err
	}
	var previous string
	for n := 1; n <= 2; n++ {
		before, err := selector.Inspect(i)
		if err != nil || before.Previous != previous {
			t.Fatalf("before: %+v %v", before, err)
		}
		target, err := release(parent)
		if err != nil {
			return err
		}
		if err = exerciseSwitch(t, l, i, before, root, target, n); err != nil {
			return err
		}
		previous = target
	}
	return nil
}

func release(parent string) (string, error) {
	target, err := os.MkdirTemp(parent, "1.2.3-")
	if err != nil {
		return "", err
	}
	// Empty mode-only files exercise link publication, never native execution.
	for _, role := range []string{"delegate", "delegate-run", "pueue", "pueued"} {
		if err = os.WriteFile(filepath.Join(target, role), nil, 0o700); err != nil {
			return "", err
		}
	}
	return target, nil
}

func exerciseSwitch(t *testing.T, l *activation.Lease, i activation.Installation, before selector.Layout, root, target string, n int) error {
	var err error
	s := l.Snapshot()
	s.Change = &activation.Change{Operation: "upgrade-v1:" + strings.Repeat(string(rune('0'+n)), 32), Phase: activation.Preparing, Installation: i, Roots: []string{root}, Target: target, Plan: json.RawMessage("{}")}
	if err = l.Save(s); err != nil {
		return err
	}
	if err = selector.Switch(l, before); !errors.Is(err, activation.ErrConflict) {
		t.Fatalf("premature: %v", err)
	}
	s.Change.Phase = activation.Granted
	if err = l.Save(s); err != nil {
		return err
	}
	for range 2 {
		if err = selector.Switch(l, before); err != nil {
			return err
		}
	}
	s.Change.Phase = activation.Resuming
	s.Bindings = []activation.Binding{{Root: root, Installation: i}}
	if err = l.Save(s); err != nil {
		return err
	}
	assertRoles(t, i, target)
	s.Change = nil
	return l.Save(s)
}

func assertRoles(t *testing.T, i activation.Installation, target string) {
	for _, role := range []string{"delegate", "delegate-run", "pueue", "pueued"} {
		got, resolveErr := filepath.EvalSymlinks(filepath.Join(i.Bin, role))
		want, wantErr := filepath.EvalSymlinks(filepath.Join(target, role))
		if resolveErr != nil || wantErr != nil || got != want {
			t.Fatalf("mixed installation: %s", role)
		}
	}
}

func TestExpiredGrantCannotMoveSelector(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	i := activation.Installation{Bin: filepath.Join(home, "bin"), Channel: "shell"}
	var expired *activation.Lease
	var before selector.Layout
	err := activation.WithLease(t.Context(), func(l *activation.Lease) error {
		expired = l
		parent, err := selector.Prepare(i)
		if err != nil {
			return err
		}
		before, err = selector.Inspect(i)
		if err != nil {
			return err
		}
		target, err := release(parent)
		if err != nil {
			return err
		}
		state := l.Snapshot()
		state.Change = &activation.Change{Operation: "upgrade-v1:" + strings.Repeat("a", 32), Phase: activation.Preparing, Installation: i, Roots: []string{filepath.Join(home, "root")}, Target: target, Plan: json.RawMessage("{}")}
		if err = l.Save(state); err != nil {
			return err
		}
		state.Change.Phase = activation.Granted
		return l.Save(state)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = selector.Switch(expired, before); !errors.Is(err, activation.ErrConflict) {
		t.Fatalf("expired lease could publish: %v", err)
	}
	if _, err = os.Lstat(selector.Link(i)); !os.IsNotExist(err) {
		t.Fatalf("selection changed: %v", err)
	}
}
