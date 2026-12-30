package transport_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/fixturepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/transporttest"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestObserveCommandOwnsNaturalStartAndWait(t *testing.T) {
	executable := testsupport.FiniteExecutable(t, "printf 'stdout\\n'; printf 'stderr\\n' >&2")
	pending := transport.StartOwned(exec.Command(executable))
	result, err := transport.ObserveCommand(context.Background(), pending, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Started || result.ExitCode != 0 || string(result.Stdout) != "stdout\n" || string(result.Stderr) != "stderr\n" {
		t.Fatalf("unexpected natural result: %+v", result)
	}
	if got := transporttest.WaitPending(t, pending); string(got.Stdout) != "stdout\n" {
		t.Fatalf("pending result differs: %+v", got)
	}
}

func TestObserveCommandDetachesCallerWithoutStoppingProcess(t *testing.T) {
	dir, permitRemoval := fixturepath.Retained(t, "transport-detach-")
	base := dir.Path()
	releasePath := filepath.Join(base, "release")
	executable := filepath.Join(base, "fake-supervisor")
	var pending *transport.Pending
	t.Cleanup(func() {
		if releaseErr := os.WriteFile(releasePath, nil, 0o600); releaseErr != nil {
			t.Error(releaseErr)
		}
		if pending != nil {
			select {
			case <-pending.Done():
			case <-time.After(hanglimit.Duration):
				t.Errorf("gated process did not join; retaining fixture %s", base)
				return
			}
		}
		permitRemoval()
	})
	if writeErr := os.WriteFile(executable, []byte("#!/bin/sh\nset -eu\nwhile [ ! -f \"$1\" ]; do sleep 0.01; done; printf 'finished\\n'\n"), 0o700); writeErr != nil {
		t.Fatal(writeErr)
	}
	pending = transport.StartOwned(exec.Command(executable, releasePath))
	_, err := transport.ObserveCommand(context.Background(), pending, 5*time.Millisecond)
	var inFlight *transport.InFlightError
	if !errors.As(err, &inFlight) || inFlight.Pending != pending || !errors.Is(err, protocol.ErrInFlight) {
		t.Fatalf("expected in-flight observation, got %v", err)
	}
	if releaseErr := os.WriteFile(releasePath, nil, 0o600); releaseErr != nil {
		t.Fatal(releaseErr)
	}
	result := transporttest.WaitPending(t, pending)
	if !result.Started || result.ExitCode != 0 || string(result.Stdout) != "finished\n" {
		t.Fatalf("detached process was not naturally reaped: %+v", result)
	}
}

func TestObserveCommandDrainsAndCapsControlOutput(t *testing.T) {
	executable := testsupport.FiniteExecutable(t, "dd if=/dev/zero bs=1048577 count=1 2>/dev/null")
	pending := transport.StartOwned(exec.Command(executable))
	result, err := transport.ObserveCommand(context.Background(), pending, hanglimit.Duration)
	if !errors.Is(err, protocol.ErrControlLimit) {
		t.Fatalf("expected output limit, got %v", err)
	}
	if len(result.Stdout) != protocol.MaxControlBytes || !result.Started {
		t.Fatalf("output cap or start state wrong: len=%d started=%v", len(result.Stdout), result.Started)
	}
	if waited := transporttest.WaitPending(t, pending); len(waited.Stdout) != protocol.MaxControlBytes {
		t.Fatalf("natural result did not retain capped output: %d", len(waited.Stdout))
	}
}

func TestObserveCommandReportsStartFailureWithoutInFlight(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing")
	pending := transport.StartOwned(exec.Command(path))
	result, err := transport.ObserveCommand(context.Background(), pending, time.Second)
	if err == nil || errors.Is(err, protocol.ErrInFlight) || result.Started || result.PID != 0 {
		t.Fatalf("start failure was misclassified: result=%+v err=%v", result, err)
	}
	if waited := transporttest.WaitPending(t, pending); waited.Started {
		t.Fatal("failed start reported as started after natural completion")
	}
}

func TestPendingResultIsCopiedAfterNaturalCompletion(t *testing.T) {
	executable := testsupport.FiniteExecutable(t, "printf 'immutable'")
	pending := transport.StartOwned(exec.Command(executable))
	result := transporttest.WaitPending(t, pending)
	if result.Err != nil || string(result.Stdout) != "immutable" {
		t.Fatalf("failed to capture original output: %+v", result)
	}
	result.Stdout[0] = 'X'
	again, done := pending.Result()
	if !done || string(again.Stdout) != "immutable" {
		t.Fatalf("pending output alias escaped: %+v", again)
	}
}

func TestPendingHandlesTraversesWrappedNestedJoins(t *testing.T) {
	first, second := transport.NewPending(nil, nil), transport.NewPending(nil, nil)
	firstError := &transport.InFlightError{Pending: first}
	secondError := &transport.InFlightError{Pending: second}
	tests := []struct {
		name string
		err  error
		want []*transport.Pending
	}{
		{name: "nil"},
		{
			name: "single wrapped error",
			err:  fmt.Errorf("observe: %w", firstError),
			want: []*transport.Pending{first},
		},
		{
			name: "joined errors",
			err:  errors.Join(firstError, secondError),
			want: []*transport.Pending{first, second},
		},
		{
			name: "wrapped nested joins deduplicate pending pointers",
			err: fmt.Errorf("outer: %w", errors.Join(
				fmt.Errorf("first: %w", firstError),
				errors.Join(
					fmt.Errorf("second: %w", secondError),
					fmt.Errorf("duplicate: %w", firstError),
				),
			)),
			want: []*transport.Pending{first, second},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := transport.PendingHandles(test.err)
			if len(got) != len(test.want) {
				t.Fatalf("pending handle count = %d, want %d: %v", len(got), len(test.want), got)
			}
			for index, pending := range test.want {
				if got[index] != pending {
					t.Fatalf("pending handle %d = %p, want %p", index, got[index], pending)
				}
			}
		})
	}
}
