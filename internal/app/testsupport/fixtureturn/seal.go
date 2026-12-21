package fixtureturn

import (
	"errors"
	"fmt"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"

	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

// WithSession records the exact session itself, publishes the raw
// stream under reference, and returns the collected outcome. It is the
// historical fixture's provider turn on the canonical seal path.
func WithSession(t *testing.T, td *taskdir.TaskDir, provider, session string, reference predicateref.PredicateRef, stdout string) *taskoutcome.OutcomeRecord {
	t.Helper()
	return Require(t, td, reference, stdout, func() error {
		return td.RecordProviderIdentity(tasksession.SessionIdentity{Provider: provider, ConversationID: session})
	})
}

// Require is the single terminal-evidence path for fixture
// tasks, predecessor and successor alike: turn runs inside the consumed start
// after the start is recorded, as a provider turn does, and may record the
// session; its stdout is then sealed under reference and collected.
func Require(t *testing.T, td *taskdir.TaskDir, reference predicateref.PredicateRef, stdout string, turn func() error) *taskoutcome.OutcomeRecord {
	t.Helper()
	outcome, err := Seal(td, reference, stdout, turn)
	if err != nil {
		t.Fatalf("seal and collect under %+v: %v", reference, err)
	}
	return outcome
}

// Seal owns the start lease for one fixture turn: PrepareStart,
// Consume, RecordStarted, turn, raw stdout, Seal, an explicit Release, then
// Collect. The lease is released on every path; a failure keeps its own error
// joined with the release result.
func Seal(td *taskdir.TaskDir, reference predicateref.PredicateRef, stdout string, turn func() error) (_ *taskoutcome.OutcomeRecord, resultErr error) {
	permit, err := td.PrepareStart(0)
	if err != nil {
		return nil, err
	}
	released := false
	defer func() {
		if !released {
			resultErr = errors.Join(resultErr, permit.Release())
		}
	}()
	if err = permit.Consume(); err != nil {
		return nil, err
	}
	if err = td.RecordStarted(0); err != nil {
		return nil, err
	}
	if err = turn(); err != nil {
		return nil, fmt.Errorf("provider turn: %w", err)
	}
	if err = td.WriteRawFiles(stdout, ""); err != nil {
		return nil, err
	}
	if _, err = td.Seal(exitrecord.InvocationStarted, 0, "", reference); err != nil {
		return nil, err
	}
	released = true
	if err = permit.Release(); err != nil {
		return nil, err
	}
	outcome, cleanupErr, collectErr := td.Collect(reference)
	if err = errors.Join(cleanupErr, collectErr); err != nil {
		return nil, err
	}
	if outcome == nil {
		return nil, errors.New("collection returned no outcome")
	}
	return outcome, nil
}
