package rebindstore

import (
	"errors"
	"fmt"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/socketfixture"
)

// New owns the short socket root until its store closes.
func New(t *testing.T) *taskdir.Store {
	t.Helper()
	store, err := open(t, taskdir.InitStore)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func open(t *testing.T, initialize func(string) (*taskdir.Store, error)) (*taskdir.Store, error) {
	t.Helper()
	root, err := socketfixture.Acquire("dlr-")
	if err != nil {
		return nil, err
	}
	var store *taskdir.Store
	t.Cleanup(func() {
		if closeErr := retire(root.Path(), store, root.Finish); closeErr != nil {
			t.Error(closeErr)
		}
	})
	store, err = initialize(root.Path())
	return store, err
}

func retire(root string, store *taskdir.Store, finish func(bool) error) error {
	if store != nil {
		if err := store.Close(); err != nil {
			return errors.Join(fmt.Errorf("retained rebind fixture %s after store closure failure: %w", root, err), finish(false))
		}
	}
	return finish(true)
}
