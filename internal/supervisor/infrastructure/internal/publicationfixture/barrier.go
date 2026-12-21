package publicationfixture

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// Barrier fails the post-link barrier of the first newly
// linked context record whose name starts with prefix.
type Barrier struct {
	faultfixture.BaseFaultInjector
	prefix string
	calls  int
}

func (f *Barrier) OnPostLinkDirBarrier(destination string) error {
	if f.calls > 0 || !strings.HasPrefix(filepath.Base(destination), f.prefix) {
		return nil
	}
	f.calls++
	return errors.New("injected context publication barrier failure")
}

func FailBarrier(prefix string) *Barrier { return &Barrier{prefix: prefix} }
func (f *Barrier) Calls() int            { return f.calls }

type Interruption struct {
	faultfixture.BaseFaultInjector
	cancel    context.CancelFunc
	published string
}

func (f *Interruption) OnAfterLinkDirBarrier(path string) error {
	f.published = path
	f.cancel()
	return nil
}

func Interrupt(cancel context.CancelFunc) *Interruption { return &Interruption{cancel: cancel} }
func (f *Interruption) Published() string               { return f.published }

type replacement struct {
	faultfixture.BaseFaultInjector
	root  string
	moved bool
}

func (f *replacement) OnAfterLinkDirBarrier(string) error {
	if f.moved {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(f.root, "root.json"))
	if err != nil {
		return err
	}
	if err = os.Rename(f.root, f.root+"-retained"); err != nil {
		return err
	}
	f.moved = true
	if err = os.Mkdir(f.root, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(f.root, "root.json"), data, 0o600)
}

func ReplaceRoot(t *testing.T, store *taskdir.Store, root string) {
	t.Helper()
	fault := &replacement{root: root}
	store.SetFaultInjector(fault)
	t.Cleanup(func() {
		if !fault.moved {
			return
		}
		if cleanupErr := os.RemoveAll(root); cleanupErr != nil {
			t.Error(cleanupErr)
		}
		if cleanupErr := os.Rename(root+"-retained", root); cleanupErr != nil {
			t.Error(cleanupErr)
		}
	})
}
