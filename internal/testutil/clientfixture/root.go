// Package clientfixture owns teardown of finite supervisor command fixtures.
package clientfixture

import (
	"io"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/testutil/socketfixture"
)

// Root keeps every fixture file alive until its command owners have closed.
type Root struct {
	t      *testing.T
	path   string
	retain bool
}

func New(t *testing.T, prefix string) *Root {
	t.Helper()
	directory, err := socketfixture.Acquire(prefix)
	if err != nil {
		t.Fatal(err)
	}
	root := &Root{t: t, path: directory.Path()}
	t.Cleanup(func() {
		if root.retain {
			t.Logf("retained supervisor fixture %s after unresolved closure", root.path)
		}
		if err := directory.Finish(!root.retain); err != nil {
			t.Error(err)
		}
	})
	return root
}

func (r *Root) Path() string { return r.path }

// Retain keeps the files if a fixture's independent daemon Wait did not complete.
func (r *Root) Retain() { r.retain = true }

// Own registers the actual command owner, including a failed Bind's client.
// Test cleanups run in reverse order, so Close joins work before root removal.
func (r *Root) Own(client io.Closer) {
	if client != nil {
		r.t.Cleanup(func() {
			if err := r.Close(client); err != nil {
				r.t.Error(err)
			}
		})
	}
}

// Close drains a setup client immediately. Retention is sticky on failure.
func (r *Root) Close(client io.Closer) error {
	if client == nil {
		return nil
	}
	err := client.Close()
	if err != nil {
		r.retain = true
	}
	return err
}
