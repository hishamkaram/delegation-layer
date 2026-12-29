package callback

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	isolatedcmd "github.com/hishamkaram/delegation-layer/internal/execution/isolated"
	"github.com/hishamkaram/delegation-layer/internal/testutil/goroutinecheck"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/raceenv"
)

func TestEnvironmentDropsEverythingButBasics(t *testing.T) {
	selected := environment([]string{"PATH=/bin", "HOME=/home/test", "PROVIDER_API_KEY=secret", "LANG=C", "LC_ALL=C", "TMPDIR=/tmp", "DELEGATE_ROOT=/private"})
	if !slices.Equal(selected, []string{"PATH=/bin", "HOME=/home/test", "LANG=C", "LC_ALL=C", "TMPDIR=/tmp"}) {
		t.Fatalf("unexpected environment keys: %d", len(selected))
	}
}

func TestRunDeliversInputAndRemovesIt(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	directory, temporary := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", temporary)
	program := filepath.Join(directory, "notify")
	if err = os.WriteFile(program, []byte("#!/bin/sh\ncat > received\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	result, err := (Runner{RunnerExecutable: self, Environment: []string{"PATH=/bin:/usr/bin"}}).Run(ctx, Command{Executable: program, Timeout: 30 * time.Second, Input: []byte("payload")})
	if err != nil || result != Succeeded {
		t.Fatalf("result %q, error %v", result, err)
	}
	if received, readErr := os.ReadFile(filepath.Join(directory, "received")); readErr != nil || string(received) != "payload" {
		t.Fatalf("program received %q, error %v", received, readErr)
	}
	if left, readErr := os.ReadDir(temporary); readErr != nil || len(left) != 0 {
		t.Fatalf("temporary input left behind: %v, error %v", left, readErr)
	}
}

func TestMain(m *testing.M) {
	if code, handled := isolatedcmd.RunOwnerMode(os.Args[1:]); handled {
		os.Exit(code)
	}
	raceenv.ShortenChildExits()
	os.Exit(goroutinecheck.Run(m))
}

func TestGoroutineLeakGuard(t *testing.T) { goroutinecheck.VerifyInstalled(t) }
