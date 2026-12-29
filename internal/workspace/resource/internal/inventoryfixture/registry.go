package inventoryfixture

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
)

type handle interface {
	comparable
	io.Closer
	Request() registrationcontract.ResourceRequest
}

// Fixture keeps each borrowed journal open until the probe and cleanup have finished.
type Fixture[R handle] struct {
	parent     string
	store      *taskdir.Store
	resources  []R
	registries []*taskdir.ControlDir
}

func (f *Fixture[R]) Store() *taskdir.Store { return f.store }
func (f *Fixture[R]) Resource() R           { return f.resources[0] }

func Open[R handle](t *testing.T, establish func(context.Context, *taskdir.Store, registrationcontract.ResourceRequest) (R, error)) *Fixture[R] {
	t.Helper()
	parent, err := os.MkdirTemp("", "inventory-read-")
	if err != nil {
		t.Fatal(err)
	}
	fixture := &Fixture[R]{parent: parent}
	t.Cleanup(func() {
		var closeErr error
		for index := len(fixture.registries) - 1; index >= 0; index-- {
			closeErr = errors.Join(closeErr, fixture.registries[index].Close())
		}
		for index := len(fixture.resources) - 1; index >= 0; index-- {
			closeErr = errors.Join(closeErr, fixture.resources[index].Close())
		}
		if fixture.store != nil {
			closeErr = errors.Join(closeErr, fixture.store.Close())
		}
		if closeErr != nil {
			t.Errorf("retain inventory reader fixture %s: %v", fixture.parent, closeErr)
			return
		}
		if removeErr := os.RemoveAll(fixture.parent); removeErr != nil {
			t.Error(removeErr)
		}
	})
	fixture.store, err = taskdir.InitStore(filepath.Join(parent, "state"))
	if err != nil {
		t.Fatal(err)
	}
	request := registrationcontract.ResourceRequest{SchemaVersion: task.SchemaVersion, RootID: fixture.store.RootID, WorkspaceID: journaltest.ID('a'), TaskID: journaltest.ID('b'), RequestSHA256: journaltest.SHA('c'), SourceCwd: filepath.Join(parent, "source"), Container: filepath.Join(parent, "container"), BudgetNanos: int64(time.Minute)}
	resource, err := establish(t.Context(), fixture.store, request)
	var zero R
	if resource != zero {
		fixture.resources = append(fixture.resources, resource)
	}
	if err != nil {
		t.Fatal(err)
	}
	return fixture
}

func (f *Fixture[R]) Load(t *testing.T, load func(context.Context, *taskdir.Store, string) (R, error)) R {
	t.Helper()
	resource, err := load(t.Context(), f.store, f.Resource().Request().WorkspaceID)
	var zero R
	if resource != zero {
		f.resources = append(f.resources, resource)
	}
	if err != nil {
		t.Fatalf("ordinary LoadResource contract changed: %v", err)
	}
	return resource
}

func (f *Fixture[R]) ProbeRegistry(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	registry, err := f.store.OpenWorkspaceRegistry(ctx, false)
	if registry != nil {
		f.registries = append(f.registries, registry)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err = registry.WithLock(ctx, func(*taskdir.ControlTransaction) error { return nil }); err != nil {
		t.Fatalf("reader retained a registry/maintenance lease: %v", err)
	}
}
