package storefixture

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

type handle interface {
	io.Closer
	comparable
}

// Owner retains the directory if a store or its dependent resources cannot close.
type Owner[S handle] struct {
	parent string
	store  S
	stores []S
	failed bool
}

func NewOwner[S handle](t *testing.T, initStore func(string) (S, error)) *Owner[S] {
	t.Helper()
	parent, err := os.MkdirTemp("", "store-owner-")
	if err != nil {
		t.Fatal(err)
	}
	fixture := &Owner[S]{parent: parent}
	t.Cleanup(func() {
		for index := len(fixture.stores) - 1; index >= 0; index-- {
			if closeErr := fixture.stores[index].Close(); closeErr != nil {
				fixture.failed = true
				t.Error(closeErr)
			}
		}
		if fixture.failed {
			t.Logf("retained Store fixture after unresolved closure: %s", fixture.parent)
			return
		}
		if removeErr := os.RemoveAll(fixture.parent); removeErr != nil {
			t.Error(removeErr)
		}
	})
	fixture.store, err = initStore(filepath.Join(parent, "state"))
	var zero S
	if fixture.store != zero {
		fixture.stores = append(fixture.stores, fixture.store)
	}
	if err != nil {
		t.Fatal(err)
	}
	return fixture
}

func (f *Owner[S]) Primary() S { return f.store }

func (f *Owner[S]) Retain() { f.failed = true }

func (f *Owner[S]) Other(t *testing.T, root string, openStore func(string) (S, error)) S {
	t.Helper()
	store, err := openStore(root)
	var zero S
	if store != zero {
		f.stores = append(f.stores, store)
	}
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func (f *Owner[S]) FirstPeer() S { return f.stores[1] }
