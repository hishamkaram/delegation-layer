package routingcleanup

import (
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Error struct {
	store *taskdir.Store
	cause error
}

func (e *Error) Error() string                 { return "scheduler routing cleanup unresolved" }
func (e *Error) Unwrap() error                 { return e.cause }
func (e *Error) RetainedStore() *taskdir.Store { return e.store }

func New(store *taskdir.Store, cause error) *Error { return &Error{store: store, cause: cause} }
func (e *Error) Settle()                           { e.store = nil }
