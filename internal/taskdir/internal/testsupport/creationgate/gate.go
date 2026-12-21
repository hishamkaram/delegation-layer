package creationgate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/scenario"
)

type Gate struct {
	faultfixture.BaseFaultInjector
	directory        string
	beforeTaskRecord bool
	failure          error
	entered          chan struct{}
	release          chan struct{}
	enteredOnce      sync.Once
}

func (g *Gate) pause() error {
	g.enteredOnce.Do(func() { close(g.entered) })
	<-g.release
	return g.failure
}

func (g *Gate) OnDirBarrier(path string) error {
	if !g.beforeTaskRecord && path == g.directory {
		return g.pause()
	}
	return nil
}

func (g *Gate) OnBeforeStageCreate(_, destination string) error {
	if g.beforeTaskRecord && destination == filepath.Join(g.directory, "task.json") {
		return g.pause()
	}
	return nil
}

func (g *Gate) RequireBoundary(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(g.directory); err != nil {
		t.Fatal("creator has not published its task directory:", err)
	}
	if _, err := os.Stat(filepath.Join(g.directory, "task.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("creator already published its task record: %v", err)
	}
	_, admissionErr := os.Stat(filepath.Join(g.directory, ".admission.lock"))
	if g.beforeTaskRecord {
		if admissionErr != nil {
			t.Fatal("prepared-record fixture has no admission lock:", admissionErr)
		}
		return
	}
	if !errors.Is(admissionErr, os.ErrNotExist) {
		t.Fatalf("directory fixture already has an admission lock: %v", admissionErr)
	}
}

// New pauses a task creator before the admission lock or immediately before task.json.
func New(directory string, beforeTaskRecord bool, failure error) *Gate {
	return &Gate{directory: directory, beforeTaskRecord: beforeTaskRecord, failure: failure, entered: make(chan struct{}), release: make(chan struct{})}
}

type result struct {
	closeTask func() error
	err       error
}

// Start waits for the gate, then returns the idempotent release and join.
// The creator transfers any directory close obligation even on failure.
func (gate *Gate) Start(t *testing.T, create func() (func() error, error)) func() error {
	t.Helper()
	done := make(chan result, 1)
	go func() {
		closeTask, err := create()
		done <- result{closeTask: closeTask, err: err}
	}()
	var once sync.Once
	var creationErr error
	join := func() error {
		once.Do(func() {
			close(gate.release)
			created := <-done
			creationErr = created.err
			if created.closeTask != nil {
				if err := created.closeTask(); err != nil {
					t.Errorf("close inventory fixture task: %v", err)
				}
			}
		})
		return creationErr
	}
	t.Cleanup(func() {
		if err := join(); err != nil && !errors.Is(err, gate.failure) {
			t.Errorf("inventory fixture creator: %v", err)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), scenario.InitializationTimeout)
	defer cancel()
	select {
	case <-gate.entered:
	case <-ctx.Done():
		t.Fatal("creator did not reach the inventory fixture boundary:", ctx.Err())
	}
	return join
}
