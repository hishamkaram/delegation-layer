package commandlog

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func ClearCommands(t *testing.T, base string) {
	t.Helper()
	ClearStatus(t, base)
	ClearGroup(t, base)
	if err := os.WriteFile(filepath.Join(base, "parallel"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "staged-capability"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func RequireNoCommands(t *testing.T, base string) {
	t.Helper()
	RequireNoStatus(t, base)
	RequireGroups(t, base, 0)
	RequireCapabilities(t, base, 0)
	parallel, err := os.ReadFile(filepath.Join(base, "parallel"))
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(parallel) != 0 {
		t.Fatalf("private admission ran a scheduling command: %q", parallel)
	}
}

func RequireSchedulingRepair(t *testing.T, base string, daemonStarts int) {
	t.Helper()
	RequireNoStatus(t, base)
	RequireGroups(t, base, 3)
	RequireCapabilities(t, base, 1)
	RequireStarts(t, base, daemonStarts)
	parallel, err := os.ReadFile(filepath.Join(base, "parallel"))
	if err != nil {
		t.Fatal(err)
	}
	if count := bytes.Count(parallel, []byte("parallel\n")); count != 1 {
		t.Fatalf("ordinary scheduling repair count=%d, want one; log=%q", count, parallel)
	}
}

func RequireCapabilities(t *testing.T, base string, want int) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(base, "staged-capability"))
	if errors.Is(err, os.ErrNotExist) && want == 0 {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if add, enqueue := bytes.Count(data, []byte("add-help\n")), bytes.Count(data, []byte("enqueue-help\n")); add != want || enqueue != want {
		t.Fatalf("staged capability probes add=%d enqueue=%d, want %d each; log=%q", add, enqueue, want, data)
	}
}

func RequireStarts(t *testing.T, base string, want int) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(base, "daemon-started"))
	if err != nil {
		t.Fatal(err)
	}
	if got := bytes.Count(data, []byte("started\n")); got != want {
		t.Fatalf("private daemon start count = %d, want %d; log=%q", got, want, data)
	}
}

func RequireNoStatus(t *testing.T, base string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(base, "status"))
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 0 {
		t.Fatalf("private admission performed a queue-wide status scan: %q", data)
	}
}

func ClearStatus(t *testing.T, base string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(base, "status"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func ClearGroup(t *testing.T, base string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(base, "group"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func RequireGroups(t *testing.T, base string, want int) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(base, "group"))
	if errors.Is(err, os.ErrNotExist) && want == 0 {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if got := bytes.Count(data, []byte("group\n")); got != want {
		t.Fatalf("private admission group command count = %d, want %d; log=%q", got, want, data)
	}
}
