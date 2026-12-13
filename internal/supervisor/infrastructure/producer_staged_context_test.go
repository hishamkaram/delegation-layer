package infrastructure

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type contextLinkCounter struct {
	taskdir.BaseFaultInjector
	links int
}

func (c *contextLinkCounter) OnLink(_, dest string) error {
	name := filepath.Base(dest)
	if strings.HasPrefix(name, "context-") || strings.HasPrefix(name, "envchunk-") {
		c.links++
	}
	return nil
}

func countContextLinks(t *testing.T, store *taskdir.Store) *contextLinkCounter {
	t.Helper()
	counter := &contextLinkCounter{}
	store.SetFaultInjector(counter)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	return counter
}

func TestElectionContextReusesCoveringStagedProof(t *testing.T) {
	f := producerFixture(t)
	staged, err := StageLaunchContextForEstablishment(t.Context(), f.journal.store, f.request.Context)
	if err != nil {
		t.Fatal(err)
	}
	request := f.request
	request.Staged = staged
	counter := countContextLinks(t, f.journal.store)
	reference, err := (&StartupAttempt{journal: f.journal}).electionContext(t.Context(), request)
	if err != nil || reference != staged.Reference() {
		t.Fatalf("covered election context = %+v, %v", reference, err)
	}
	if counter.links != 0 {
		t.Fatalf("covered context was republished %d times", counter.links)
	}
}

func TestElectionContextStagesWithoutCoveringProof(t *testing.T) {
	f := producerFixture(t)
	other := f.request.Context.Clone()
	other.ControlEnvironment = append(other.ControlEnvironment, "DELEGATE_TEST_OTHER_CONTEXT=1")
	otherProof, err := StageLaunchContextForEstablishment(t.Context(), f.journal.store, other)
	if err != nil {
		t.Fatal(err)
	}
	for name, proof := range map[string]StagedLaunchContext{"absent": {}, "other-context": otherProof} {
		t.Run(name, func(t *testing.T) {
			request := f.request
			request.Staged = proof
			counter := countContextLinks(t, f.journal.store)
			reference, err := (&StartupAttempt{journal: f.journal}).electionContext(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			if err = reference.ValidateContext(f.request.Context, f.journal.pin.Root(), f.journal.pin.RootID()); err != nil {
				t.Fatalf("election staged the wrong context: %v", err)
			}
			if counter.links == 0 {
				t.Fatal("uncovered context was not staged by election")
			}
		})
	}
}

func TestStageLaunchContextForEstablishmentMintsNoProofOnFailure(t *testing.T) {
	f := producerFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	staged, err := StageLaunchContextForEstablishment(ctx, f.journal.store, f.request.Context)
	if err == nil {
		t.Fatal("canceled staging succeeded")
	}
	if staged.covers(f.journal.pin, f.request.Context) {
		t.Fatal("failed staging minted a covering proof")
	}
}

func TestProducerStagedProofWithMissingContextNeverStarts(t *testing.T) {
	f := producerFixture(t)
	releaseProducerFixtureLease(t, f)
	staged, err := StageLaunchContextForEstablishment(t.Context(), f.journal.store, f.request.Context)
	if err != nil {
		t.Fatal(err)
	}
	name, err := contextName(staged.Reference())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(f.journal.store.Root, "infrastructure", name)); err != nil {
		t.Fatal(err)
	}
	request := f.request
	request.Staged = staged
	starts := 0
	attempt, err := producerInvocation(t).establishOutside(t.Context(), f.journal.store, request, f.host, producerNative{start: func(*exec.Cmd) error { starts++; return errors.New("unexpected Start") }})
	ownProducerAttempt(t, attempt)
	if err == nil || starts != 0 {
		t.Fatalf("missing staged context: starts=%d err=%v", starts, err)
	}
}
