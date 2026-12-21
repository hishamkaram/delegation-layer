package handofflaunch

import (
	"context"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

// handoffOwnerExecutable is the normalized maintenance executable a recorded
// launch receives; the recorder executes nothing.
const handoffOwnerExecutable = "/opt/delegate/bin/delegate-run"

// Captured is a guardian's captured launch scope. Only its
// bounded control variables may reach the launched owner.
func Captured() []string {
	return []string{"PATH=/captured/bin", "DELEGATE_HANDOFF_UNSCOPED=1", "HOME=/captured/home"}
}

type guardianOwnerLaunch struct {
	executable  string
	root        string
	environment []string
	bounded     bool
}

// Recorder records each maintenance owner launch a guardian's
// post-run custody step requests and starts no process. before, when set,
// runs at the launch point; err is the launch result.
type Recorder struct {
	before   func()
	err      error
	launches []guardianOwnerLaunch
}

func (l *Recorder) launch(ctx context.Context, executable, root string, environment []string) error {
	if l.before != nil {
		l.before()
	}
	_, bounded := ctx.Deadline()
	l.launches = append(l.launches, guardianOwnerLaunch{
		executable: executable, root: root, environment: slices.Clone(environment), bounded: bounded && ctx.Err() == nil,
	})
	return l.err
}

func New(before func(), failure error) *Recorder {
	return &Recorder{before: before, err: failure}
}
func (l *Recorder) Refuse(failure error) { l.err = failure }
func (l *Recorder) Options() pueue.Options {
	return pueue.Options{ControlOwnerExecutable: handoffOwnerExecutable, PrivateMaintenanceLauncher: l.launch}
}

// RequireOnce requires exactly one bounded launch of the normalized
// executable for root, with only the captured scope's bounded variables.
func (l *Recorder) RequireOnce(t *testing.T, root string) string {
	t.Helper()
	wantEnvironment := []string{"PATH=/captured/bin", "HOME=/captured/home"}
	if len(l.launches) != 1 {
		t.Fatalf("maintenance owner launches = %+v, want exactly one", l.launches)
	}
	got := l.launches[0]
	if got.executable != handoffOwnerExecutable || got.root != root || !slices.Equal(got.environment, wantEnvironment) || !got.bounded {
		t.Fatalf("maintenance owner launch = %+v, want %s for %s with %q under a live bound", got, handoffOwnerExecutable, root, wantEnvironment)
	}
	return got.root
}

func (l *Recorder) RequireNone(t *testing.T) {
	t.Helper()
	if len(l.launches) != 0 {
		t.Fatalf("maintenance owner launches = %+v, want none", l.launches)
	}
}
