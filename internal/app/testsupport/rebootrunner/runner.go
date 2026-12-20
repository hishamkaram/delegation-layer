package rebootrunner

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootjournal"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Setup selects which production records the predecessor receives. The
// provider never published outcome.json or a stop request, and published
// provider.exit only when Seal is set.
type Setup struct {
	// Prior makes the predecessor itself a continuation holding the session
	// claim. Nil is a first-turn predecessor that owns no claim.
	Prior *taskspec.PriorSession
	// Identity records the provider identity (provider.ref.json).
	Identity bool
	Stage    rebootjournal.Stage
	// HoldRunnerLease keeps the first-turn runner lease acquired.
	HoldRunnerLease bool
	// LaunchEnvironment records the launch environment a successor reuses.
	LaunchEnvironment bool
	// Seal writes raw output and provider.exit under the consumed start
	// permit, so the reboot left sealed evidence that was never collected.
	Seal bool
	// SealExitCode selects the sealed invocation result; zero is a successful turn.
	SealExitCode int
	// Unstarted records no start permit, raw output or provider.start: the
	// runner stopped before preparing its provider start.
	Unstarted bool
}

// Record replays the first-turn runner through production
// stores only: claim, start permit, provider identity, lifetime journal.
func (setup Setup) Record(t *testing.T, td *taskdir.TaskDir, req *taskspec.TaskRecord) {
	t.Helper()
	if setup.Prior != nil {
		if err := td.ClaimSession(req.Provider, setup.Prior.ConversationID); err != nil {
			t.Fatal(err)
		}
	}
	if setup.Unstarted {
		// The runner prepares its provider start only after the guardian
		// acknowledges its hello, so it left no start records at all.
		rebootjournal.Record(t, td, setup.Stage)
		return
	}
	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	releasePermit := func() {
		if released {
			return
		}
		released = true
		if releaseErr := permit.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}
	if setup.HoldRunnerLease {
		t.Cleanup(releasePermit)
	} else {
		defer releasePermit()
	}
	if err = permit.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordStarted(0); err != nil {
		t.Fatal(err)
	}
	if setup.Identity {
		identity := tasksession.SessionIdentity{Provider: req.Provider, ConversationID: rebootConversation(setup)}
		if err = td.RecordProviderIdentity(identity); err != nil {
			t.Fatal(err)
		}
	}
	if setup.Seal {
		sealRebootTurn(t, td, setup.SealExitCode)
	}
	rebootjournal.Record(t, td, setup.Stage)
}

func sealRebootTurn(t *testing.T, td *taskdir.TaskDir, exitCode int) {
	t.Helper()
	if err := td.WriteRawFiles("answer\n", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := td.Seal(exitrecord.InvocationStarted, exitCode, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
}

func rebootConversation(setup Setup) string {
	if setup.Prior != nil {
		return setup.Prior.ConversationID
	}
	return "reboot-first-turn"
}
