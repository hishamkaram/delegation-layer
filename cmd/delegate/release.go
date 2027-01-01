package main

import (
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/entry"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/viewing"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
)

// release is the installation this process belongs to. Only the start of the
// process can tell: a later update selects another release, and then this one
// looks like a build that no installation manages.
type release struct {
	own   entry.Selection
	state activation.State
	// unknown is why the installation could not be told.
	unknown error
}

// thisRelease reads the installation. A contained process belongs to none.
func thisRelease() release {
	if containedInvocation() {
		return release{}
	}
	state, err := activation.Read()
	if err != nil {
		return release{unknown: err}
	}
	own, err := entry.Current(state)
	return release{own: own, state: state, unknown: err}
}

// viewing returns the selected release if it should show the task instead.
func (r release) viewing(explicitRoot string) (string, error) {
	if r.unknown != nil {
		return "", r.unknown
	}
	root, err := statepath.ResolveRoot(explicitRoot)
	if err != nil {
		return "", diagnostic.Root.Wrap(err)
	}
	return viewing.Release(r.own, r.state, root, version)
}

// mayStart reads again which release is selected, because that may have changed
// while the person was reading.
func (r release) mayStart(root string) error {
	if r.unknown != nil {
		return r.unknown
	}
	if containedInvocation() {
		return nil
	}
	state, err := activation.Read()
	if err != nil {
		return err
	}
	return viewing.MayStart(r.own, state, root)
}
