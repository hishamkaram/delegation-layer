package taskdir

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/submitfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

// A winner is reported only once every check of its directory passed. With
// the alternate payload unreadable the passive inspection reports no winner
// beside its error, and the durable inspection returns no inspection at all.
// Once the payload is readable both report the winner and its diagnostic.
func TestIncompleteInspectionReportsNoWinner(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	executionfixture.Seal(t, td)
	winner := executionfixture.Collect(t, td.Collect)
	other := "publish.reject"
	if winner.Payload.Basename == other {
		other = "result.txt"
	}
	extra := filepath.Join(td.Dir, other)
	testassert.Must(t, os.WriteFile(extra, []byte("extra"), 0o000))

	passive, err := td.InspectContext(t.Context())
	if err == nil || passive == nil || passive.Terminal() || passive.Outcome != nil {
		t.Fatalf("passive inspection with an unreadable payload = %+v, %v; want no winner beside the error", passive, err)
	}
	durable, err := td.InspectDurableContext(t.Context())
	if err == nil || durable != nil {
		t.Fatalf("durable inspection with an unreadable payload = %+v, %v; want no inspection beside the error", durable, err)
	}
	testassert.Must(t, os.Chmod(extra, 0o600))
	durable, err = td.InspectDurableContext(t.Context())
	if err != nil || !durable.Terminal() || durable.Outcome == nil || durable.ExtraPayloadDiagnostic == "" {
		t.Fatalf("durable inspection with a readable payload = %+v, %v; want the winner and its diagnostic", durable, err)
	}
}

// An inspection that a caller acts on proves the task directory it read; a
// report of current state reads the same records without any barrier.
func TestDurableInspectionProvesTheTaskDirectory(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)

	observed := prooffixture.FailTaskDirectory(td.Dir)
	s.SetFaultInjector(observed)
	t.Cleanup(func() { s.SetFaultInjector(nil) })
	passive, err := td.InspectContext(t.Context())
	if err != nil || !passive.SubmitExists || len(observed.Barriers()) != 0 {
		t.Fatalf("report inspection = %+v, %v with barriers %v; want the submission and no barrier", passive, err, observed.Barriers())
	}
	if unproven, inspectErr := td.InspectDurableContext(t.Context()); unproven != nil || !errors.Is(inspectErr, prooferr.ErrUncertainDurability) {
		t.Fatalf("inspection with a failed barrier = %+v, %v; want uncertain durability and no inspection", unproven, inspectErr)
	}

	observed.Recover()
	inspection, err := td.InspectDurableContext(t.Context())
	if err != nil || !inspection.SubmitExists {
		t.Fatalf("proven inspection = %+v, %v; want the submission", inspection, err)
	}
}
