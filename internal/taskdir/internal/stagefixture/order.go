package stagefixture

import (
	"errors"
	"path/filepath"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

type Ordered struct {
	faultfixture.BaseFaultInjector
	target string
	fail   string
	events []string
}

func (f *Ordered) record(kind, path string) error {
	name := filepath.Base(path)
	f.events = append(f.events, kind+":"+name)
	if kind == f.fail && (f.target == "" || name == f.target) {
		return errors.New("injected " + kind)
	}
	return nil
}

func (f *Ordered) OnStageWrite(path string, b []byte) (int, error) {
	if f.fail == "short-write" && filepath.Base(path) == f.target {
		return len(b) - 1, nil
	}
	return len(b), f.record("write", path)
}
func (f *Ordered) OnStageBarrier(p string) error        { return f.record("file-barrier", p) }
func (f *Ordered) OnStageClose(p string) error          { return f.record("close", p) }
func (f *Ordered) OnLink(_, p string) error             { return f.record("link", p) }
func (f *Ordered) OnPostLinkDirBarrier(p string) error  { return f.record("post-link", p) }
func (f *Ordered) OnAfterLinkDirBarrier(p string) error { return f.record("after-barrier", p) }
func (f *Ordered) OnCleanupDestination(dest, _ string) error {
	return f.record("cleanup-destination", dest)
}
func (f *Ordered) OnCleanupUnlink(p string) error     { return f.record("cleanup", p) }
func (f *Ordered) OnCleanupDirBarrier(p string) error { return f.record("cleanup-barrier", p) }
func (f *Ordered) OnDirBarrier(p string) error        { return f.record("directory", p) }
func (f *Ordered) OnParentDirBarrier(p string) error  { return f.record("parent", p) }
func (f *Ordered) OnRawWrite(p string) error          { return f.record("raw-write", p) }
func (f *Ordered) OnRawBarrier(p string) error        { return f.record("raw-barrier", p) }
func (f *Ordered) OnRawClose(p string) error          { return f.record("raw-close", p) }
func (f *Ordered) OnRawDirBarrier(p string) error     { return f.record("raw-directory", p) }

func Track(target, fail string) *Ordered { return &Ordered{target: target, fail: fail} }

func (f *Ordered) Events() []string { return slices.Clone(f.events) }

func (f *Ordered) ClearEvents() { f.events = nil }

func (f *Ordered) Recover() {
	f.fail = ""
	f.events = nil
}
