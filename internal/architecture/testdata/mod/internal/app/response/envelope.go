package response

import (
	_ "example.test/fixture/internal/app/responsehuman" // want "ownership/import response data imports presentation"
	journal "example.test/fixture/internal/taskdir"
)

// A descriptor conveys no access to storage.
type Envelope struct{ Logs []journal.LogDescriptor }

type Trusted = journal.ControlDir // want "ownership/capability storage capability ControlDir"

type BadEnvelope struct {
	Authority *Trusted // want "ownership/capability storage capability ControlDir"
}

// An initializer can retain authority without invoking it.
var Promote = (*journal.Store).ProveTaskExecutionClosureContext // want "ownership/capability storage capability Store" "ownership/capability storage capability Store"
