package collection_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collection"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/rowfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueidentity"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// concurrentWinnerStopFault publishes a hidden winner when a stop
// observation is linked, as a concurrent collector would, and refuses that
// observation's proof while armed.
type concurrentWinnerStopFault struct {
	faultfixture.BaseFaultInjector
	stopDir, taskDir, hidden string
	names                    []string
	armed                    bool
	refused                  int
	revealErr                error
}

func (f *concurrentWinnerStopFault) OnPostLinkDirBarrier(path string) error {
	if !f.armed || filepath.Dir(path) != f.stopDir {
		return nil
	}
	f.refused++
	for _, name := range f.names {
		f.revealErr = errors.Join(f.revealErr, os.Rename(filepath.Join(f.hidden, name), filepath.Join(f.taskDir, name)))
	}
	return errors.New("injected stop observation barrier failure")
}

// A watching collection that records an owed budget-stop observation ends
// its pass on that record's failed proof, even when a winner published
// concurrently is visible to the pass's fallback inspection; once the proof
// succeeds a later collection reports the winner.
func TestWatchingCollectionStopsOnAnUnprovenStopObservation(t *testing.T) {
	store, template, _ := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, template) })
	td, req, client, options, _ := rowfixture.BoundTask(t, store, template, rowfixture.Ended)
	recordFakeSupervisorReceipt(t, td, req, client)
	winner, fault := publishBudgetStoppedWinnerHidden(t, td)
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	collect := func() (collection.CollectionResult, error) {
		return collection.CollectContext(t.Context(), store.Root, td, collection.CollectionOptions{
			Watch: 10 * time.Second, ObserveSupervisor: true, Registry: predicate.Default,
			Supervisor: superroute.SupervisorOptions{Options: options},
		})
	}
	result, err := collect()
	if fault.revealErr != nil {
		t.Fatal(fault.revealErr)
	}
	if !errors.Is(err, prooferr.ErrUncertainDurability) || fault.refused != 1 || result.Completion != nil {
		t.Fatalf("watching collection over an unproven stop observation = completion %+v, %v after %d refused proofs; want the uncertainty and no completion", result.Completion, err, fault.refused)
	}
	fault.armed = false
	result, err = collect()
	if err != nil || result.Completion == nil || result.Completion.Outcome == nil || result.Completion.Outcome.EvidenceSHA256 != winner.EvidenceSHA256 {
		t.Fatalf("collection after the proof recovered = completion %+v, %v; want the published winner", result.Completion, err)
	}
}

// recordFakeSupervisorReceipt submits the task to the fake supervisor's row 7.
func recordFakeSupervisorReceipt(t *testing.T, td *taskdir.TaskDir, req *taskspec.TaskRecord, client *pueue.Client) {
	t.Helper()
	permit, err := td.PrepareSubmission(client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(permit.Consume(), permit.Release()); err != nil {
		t.Fatal(err)
	}
	_, meta, spec, metaHash, err := td.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	row := queueobservation.Observation{Matched: true, NumericTaskID: 7, Identity: queueidentity.TaskIdentity(req, meta, spec, metaHash, nil), Binding: client.Binding()}
	receipt, err := row.Receipt()
	if err != nil {
		t.Fatal(err)
	}
	if err = td.RecordSupervisorReceipt(*receipt); err != nil {
		t.Fatal(err)
	}
}

// publishBudgetStoppedWinnerHidden publishes the task's winner under an owed
// budget stop, then hides the winner's records in an armed fault that reveals
// them when the stop observation is linked.
func publishBudgetStoppedWinnerHidden(t *testing.T, td *taskdir.TaskDir) (*taskoutcome.OutcomeRecord, *concurrentWinnerStopFault) {
	t.Helper()
	start, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(start.Consume(), td.RecordStarted(0), td.WriteRawFiles("answer\n", "")); err != nil {
		t.Fatal(err)
	}
	stop, err := td.PrepareStop("budget", "budget", time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(stop.Consume(), stop.Release()); err != nil {
		t.Fatal(err)
	}
	if _, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	if err = start.Release(); err != nil {
		t.Fatal(err)
	}
	winner, cleanupErr, err := td.Collect(predicateref.FixturePredicateRef())
	if errors.Join(cleanupErr, err) != nil {
		t.Fatal(errors.Join(cleanupErr, err))
	}
	fault := &concurrentWinnerStopFault{stopDir: filepath.Join(td.Dir, "stop"), taskDir: td.Dir, hidden: t.TempDir(), names: []string{"outcome.json", "provider.exit", winner.Payload.Basename}, armed: true}
	for _, name := range fault.names {
		if err = os.Rename(filepath.Join(td.Dir, name), filepath.Join(fault.hidden, name)); err != nil {
			t.Fatal(err)
		}
	}
	return winner, fault
}
