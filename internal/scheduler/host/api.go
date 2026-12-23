// Package host owns the user-started scheduler host, its exclusive H lease,
// intent journal, authenticated controls and single child Start/Wait lifecycle.
// The child application owns E and SQLite calendar/task authority.
package host

import (
	"context"

	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

const (
	ChildReadFDFlag  = "--scheduler-host-read-fd"
	ChildWriteFDFlag = "--scheduler-host-write-fd"
	// ChildBusyExitCode is reserved for a resident that could not acquire E.
	// The host reports waiting_for_prior_runtime instead of a runtime crash.
	ChildBusyExitCode = 3
)

// Config is an explicit, retained launch context. RunnerExecutable is the
// installation resolver's selected managed runner. Environment must be nonnil;
// an empty slice intentionally supplies an empty environment. No launch context
// is written to durable host records or public diagnostics.
type Config struct {
	Store            *taskdir.Store
	Executable       string
	RunnerExecutable string
	Args             []string
	Environment      []string
	Directory        string
	// Retention is resolved under H before the host publishes its epoch.
	Retention hostretention.Request
	// Upgrade is supplied only by the foreground CLI which owns re-entry.
	Upgrade *Upgrade
}

type Upgrade struct {
	PueueConfig string
	Pending     func(string) (bool, error)
	Restart     func(olderThan string)
	Interrupted func(context.Context) bool
	Handoff     func() (operation, prior string, source hostretention.Source, err error)
	// Returning authenticates the coordinator's rollback to this exact
	// participant before the live host may restart its original child.
	Returning func(operation, epoch string, status hostretention.Status) error
	// MaintenancePending also covers the window in which replacements
	// may start, but the installation owner has not verified all services.
	MaintenancePending func(string) (bool, error)
	// RecoverySessionLost applies only when a login-bound replacement
	// loses its session before installation recovery has completed.
	RecoverySessionLost func(context.Context, string) (bool, error)
}

// ChildConfig binds inherited pollable pipes to this application's already
// held E lease. RunChild completes live confirmation before invoking Run.
type ChildConfig struct {
	RootID      string
	ReadFD      int
	WriteFD     int
	BeforeReady func(context.Context) error
}
