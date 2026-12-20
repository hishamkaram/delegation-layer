package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/runnermigration"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

func TestManagedRunnerMigrationIsBoundToImmutableTaskRecords(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	req, meta, brief := taskfixture.Input(t, store.RootID)
	runner := filepath.Join(t.TempDir(), "delegate-run")
	meta.RunnerExecutable = runner
	td, err := store.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, td.Close()) }()

	testassert.Must(t, td.RecordManagedRunnerMigrationContext(context.Background()))
	recorded, readErr := td.HasManagedRunnerMigration()
	if readErr != nil || !recorded {
		t.Fatalf("managed runner migration receipt = %v, err=%v", recorded, readErr)
	}
	_, savedMeta, err := td.PreparedRecords()
	testassert.Must(t, err)
	if savedMeta.RunnerOwnership != "" || savedMeta.RunnerExecutable != runner {
		t.Fatalf("migration changed immutable task metadata: %+v", savedMeta)
	}

	recordPath := filepath.Join(td.Dir, runnermigration.Name)
	var record runnermigration.Record
	testassert.Must(t, store.readRecord(recordPath, &record))
	if record.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 || record.RunnerSHA256 != "" {
		t.Fatalf("new migration receipt retained executable byte identity: %+v", record)
	}
	record.MetaSHA256 = strings.Repeat("f", 64)
	data, err := controlrecord.MarshalCanonical(record)
	testassert.Must(t, err)
	testassert.Must(t, os.WriteFile(recordPath, data, 0o600))
	if _, err = td.HasManagedRunnerMigration(); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("migration receipt with a different metadata hash was accepted: %v", err)
	}
}

func TestManagedRunnerMigrationPreservesHistoricalReceipt(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	req, meta, brief := taskfixture.Input(t, store.RootID)
	meta.RunnerExecutable = filepath.Join(t.TempDir(), "historical-runner")
	td, err := store.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, td.Close()) }()
	_, _, specSHA, metaSHA, err := td.loadAndValidatePreparedSetContext(context.Background())
	testassert.Must(t, err)
	legacy := runnermigration.Record{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID,
		TaskID: td.TaskID, SpecSHA256: specSHA, MetaSHA256: metaSHA,
		RunnerExecutable: meta.RunnerExecutable, RunnerSHA256: strings.Repeat("a", 64),
	}
	before, err := controlrecord.MarshalCanonical(legacy)
	testassert.Must(t, err)
	path := filepath.Join(td.Dir, runnermigration.Name)
	testassert.Must(t, os.WriteFile(path, before, 0o600))
	testassert.Must(t, td.RecordManagedRunnerMigrationContext(context.Background()))
	after, err := os.ReadFile(path)
	testassert.Must(t, err)
	if string(before) != string(after) {
		t.Fatal("ownership replay rewrote historical receipt")
	}
}

// A legacy runner migration receipt is derived from the prepared records, so
// those records are proven before the receipt can be published.
func TestManagedRunnerMigrationProvesItsTaskRecordsBeforePublishing(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	req, meta, brief := taskfixture.Input(t, store.RootID)
	meta.RunnerExecutable = filepath.Join(t.TempDir(), "delegate-run")
	td, err := store.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	store.SetFaultInjector(prooffixture.Fail(nil, []string{td.Dir}))
	for attempt := range 2 {
		if err = td.RecordManagedRunnerMigrationContext(t.Context()); !errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("attempt %d over unproven task records = %v", attempt, err)
		}
		testfiles.RequireAbsent(t, filepath.Join(td.Dir, runnermigration.Name))
	}
	store.SetFaultInjector(nil)
	testassert.Must(t, td.RecordManagedRunnerMigrationContext(t.Context()))
	if recorded, readErr := td.HasManagedRunnerMigration(); readErr != nil || !recorded {
		t.Fatalf("migration after the proof succeeded = %v, %v", recorded, readErr)
	}
}
