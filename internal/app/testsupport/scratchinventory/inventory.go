package scratchinventory

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func RequireEmpty(t *testing.T, path string) {
	t.Helper()
	entries, err := os.ReadDir(path)
	if err != nil || len(entries) != 0 {
		t.Fatalf("baseline scratch retained invocation files: entries=%v err=%v", entries, err)
	}
}

type Inventory struct {
	entries map[string]os.FileInfo
	err     error
}

func Read(parent string) Inventory {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return Inventory{err: err}
	}
	inventory := Inventory{entries: make(map[string]os.FileInfo, len(entries))}
	for _, entry := range entries {
		info, infoErr := entry.Info()
		if infoErr != nil {
			return Inventory{err: infoErr}
		}
		inventory.entries[entry.Name()] = info
	}
	return inventory
}

// Execution binds its verified command before start-entry and preflight. Its
// portable materialization is already owned then; the baseline must add one
// distinct directory and preserve that exact verifier resource until Close.
func invocation(before, during Inventory) (string, error) {
	if err := errors.Join(before.err, during.err); err != nil {
		return "", err
	}
	if len(before.entries) > 1 || len(during.entries) != len(before.entries)+1 {
		return "", fmt.Errorf("want one new baseline directory: before=%v during=%v", before.entries, during.entries)
	}
	for name, prior := range before.entries {
		current, present := during.entries[name]
		if !prior.IsDir() || !strings.HasPrefix(name, "delegation-layer-verified-") || !present || !os.SameFile(prior, current) {
			return "", fmt.Errorf("preflight did not preserve its bound verifier directory %q", name)
		}
	}
	for name, current := range during.entries {
		if _, inherited := before.entries[name]; inherited {
			continue
		}
		if !current.IsDir() || !strings.HasPrefix(name, "delegate-turn-baseline-") {
			return "", fmt.Errorf("unexpected preflight scratch entry %q", name)
		}
		return name, nil
	}
	return "", errors.New("acknowledged Git command has no invocation scratch")
}

func RequireInvocation(t *testing.T, parent string, before <-chan Inventory) string {
	t.Helper()
	var initial Inventory
	select {
	case initial = <-before:
	default:
		t.Fatal("Git acknowledged entry before the execution start-entry observation")
	}
	name, err := invocation(initial, Read(parent))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("scratch owners while Git is blocked: bound_verifier=%d baseline=%s", len(initial.entries), name)
	return filepath.Join(parent, name)
}
