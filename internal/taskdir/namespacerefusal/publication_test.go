package namespacerefusal_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/connectorfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestConnectorCancelledFenceCreatesNothing(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	connectorfixture.Enable(t, store)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := store.FenceTaskNamespaceContext(ctx, strings.Repeat("f", 32), nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled fence = %v", err)
	}
	refusal, err := store.ReadNamespaceRefusalContext(t.Context(), strings.Repeat("f", 32))
	testassert.Must(t, err)
	if refusal != nil {
		t.Fatal("cancelled control committed refusal")
	}
}

type connectorAbsentWriteFailure struct {
	faultfixture.BaseFaultInjector
	target string
	links  int
}

func (f *connectorAbsentWriteFailure) OnLink(_, destination string) error {
	if destination != f.target {
		return nil
	}
	f.links++
	if f.links == 1 {
		return errors.New("fixture first publication absent")
	}
	return nil
}

func TestConnectorAbsentRefusalWriteReplaysExactCandidate(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	connectorfixture.Enable(t, store)
	id := strings.Repeat("c", 32)
	injector := &connectorAbsentWriteFailure{target: filepath.Join(store.Root, "task-refusals", id+".json")}
	store.SetFaultInjector(injector)
	result, err := store.FenceTaskNamespaceContext(t.Context(), id, nil)
	store.SetFaultInjector(nil)
	testassert.Must(t, err)
	if result.Resolution != "permanently_refused" || result.Refusal.TaskID != id || injector.links != 2 {
		t.Fatalf("absent replay=%+v links=%d", result, injector.links)
	}
	exists, err := store.TaskEntryExists(id)
	testassert.Must(t, err)
	if exists {
		t.Fatal("refusal recovery fabricated ordinary task records")
	}
}
