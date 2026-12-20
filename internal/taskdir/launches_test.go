package taskdir

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/lifetime/launchset"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/controlpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/launchinventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/scenario"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

const (
	capacityTestStartedAt = "2026-01-02T03:04:05Z"
	formerLaunchLimit     = 64
)

func registeredCapacityTask(t testing.TB) (*TaskDir, string) {
	t.Helper()
	store, err := InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Errorf("close store: %v", closeErr)
		}
	})
	req, meta, brief := taskfixture.Input(t, store.RootID)
	td, err := store.CreateTask(req.TaskID, req, brief, meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Errorf("close task: %v", closeErr)
		}
	})
	owner, err := ownerlease.Acquire(context.Background(), t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Errorf("release owner: %v", releaseErr)
		}
	})
	deadline := time.Now().Add(time.Hour).UTC()
	if _, err = td.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "process-group-plan-capacity", BootID: "boot-token", Deadline: deadline,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = td.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID: "process-group:capacity", BootID: "boot-token", Deadline: deadline,
	}); err != nil {
		t.Fatal(err)
	}
	digest, err := td.LifetimeRegistrationDigest()
	if err != nil {
		t.Fatal(err)
	}
	return td, digest
}

func capacityLaunchRecord(td *TaskDir, registrationDigest string, sequence uint64, processStart string) lifetimerecord.LifetimeLaunchRecord {
	return lifetimerecord.LifetimeLaunchRecord{
		SchemaVersion: task.SchemaVersion, RootID: td.store.RootID, TaskID: td.TaskID,
		RegistrationSHA256: registrationDigest, Sequence: sequence, PID: 1000 + int(sequence),
		ProcessStart: processStart, PGID: 1000 + int(sequence), StartedAt: capacityTestStartedAt,
	}
}

// seedTaskLaunchFile writes one valid canonical launch record without the
// durable writer, so boundary tests need not run thousands of barriers.
func seedTaskLaunchFile(t testing.TB, td *TaskDir, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(td.Dir, lifetimepath.Directory, name), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func seedTaskLaunch(t testing.TB, td *TaskDir, registrationDigest string, sequence uint64, processStart string) {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(capacityLaunchRecord(td, registrationDigest, sequence, processStart))
	if err != nil {
		t.Fatal(err)
	}
	seedTaskLaunchFile(t, td, launchinventory.TaskName(sequence), data)
}

// processStartForCanonicalSize pads a launch record to an exact canonical size.
func processStartForCanonicalSize(t testing.TB, td *TaskDir, registrationDigest string, sequence uint64, size int) string {
	t.Helper()
	base, err := controlrecord.MarshalCanonical(capacityLaunchRecord(td, registrationDigest, sequence, "x"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Repeat("x", size-len(base)+1)
}

// The ordinary store records, reads and terminates more launches than the
// former 64-launch namespace through its durable writer.
func TestTaskLifetimeLaunchesPersistBeyondFormerLimit(t *testing.T) {
	td, _ := registeredCapacityTask(t)
	count := uint64(formerLaunchLimit + 6)
	for sequence := uint64(1); sequence <= count; sequence++ {
		if _, err := td.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{Sequence: sequence, PID: 1000 + int(sequence), ProcessStart: "native:start", PGID: 1000 + int(sequence)}); err != nil {
			t.Fatalf("record launch %d: %v", sequence, err)
		}
	}
	launches, err := td.ReadLifetimeLaunches()
	testassert.Must(t, err)
	termination, err := td.RecordLifetimeTermination(lifetimerecord.LifetimeTerminationRecovery)
	testassert.Must(t, err)
	digest, err := launchset.LifetimeLaunchSetDigest(launches)
	testassert.Must(t, err)
	if uint64(len(launches)) != count || termination.LaunchCount != count || termination.LaunchSetSHA256 != digest {
		t.Fatalf("launches = %d, termination = %d %s, want %d %s", len(launches), termination.LaunchCount, termination.LaunchSetSHA256, count, digest)
	}
}

// The full namespace is readable; any name beyond it is refused by the
// inventory before a record is read, so an unreadable record cannot mask it.
func TestTaskLifetimeLaunchInventoryAdmitsFullNamespaceOnly(t *testing.T) {
	td, digest := registeredCapacityTask(t)
	for sequence := uint64(1); sequence <= launchset.MaxLifetimeLaunches; sequence++ {
		seedTaskLaunch(t, td, digest, sequence, "native:start")
	}
	launches, err := td.ReadLifetimeLaunches()
	testassert.Must(t, err)
	if uint64(len(launches)) != launchset.MaxLifetimeLaunches {
		t.Fatalf("launches = %d, want %d", len(launches), launchset.MaxLifetimeLaunches)
	}
	seedTaskLaunchFile(t, td, launchinventory.TaskName(1), []byte("not a record"))
	seedTaskLaunchFile(t, td, launchinventory.TaskName(launchset.MaxLifetimeLaunches+1), nil)
	if _, err = td.ReadLifetimeLaunches(); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("read beyond namespace = %v, want evidence fault before any record read", err)
	}
}

// The aggregate byte limit holds independently of the count: 64 maximal
// records remain readable, and a 65th is refused before publication.
func TestTaskLifetimeLaunchesEnforceAggregateBytesBeforePublication(t *testing.T) {
	td, digest := registeredCapacityTask(t)
	for sequence := uint64(1); sequence <= formerLaunchLimit; sequence++ {
		seedTaskLaunch(t, td, digest, sequence, processStartForCanonicalSize(t, td, digest, sequence, controlrecord.MaxControlRecordSize))
	}
	launches, err := td.ReadLifetimeLaunches()
	testassert.Must(t, err)
	if len(launches) != formerLaunchLimit {
		t.Fatalf("launches = %d, want %d maximal records", len(launches), formerLaunchLimit)
	}
	// The existing winner is already counted: rerecording it at the exact
	// byte limit succeeds instead of counting it twice.
	last := launches[formerLaunchLimit-1]
	if _, err = td.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{Sequence: last.Sequence, PID: last.PID, ProcessStart: last.ProcessStart, PGID: last.PGID}); err != nil {
		t.Fatalf("idempotent rerecord at the byte limit: %v", err)
	}
	next := uint64(formerLaunchLimit + 1)
	_, err = td.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{Sequence: next, PID: 2000, ProcessStart: strings.Repeat("x", 1024), PGID: 2000})
	if !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("write beyond aggregate bytes = %v, want evidence fault", err)
	}
	if _, statErr := os.Stat(filepath.Join(td.Dir, lifetimepath.Directory, launchinventory.TaskName(next))); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("refused launch record was published: %v", statErr)
	}
	seedTaskLaunch(t, td, digest, next, "native:start")
	if _, err = td.ReadLifetimeLaunches(); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("read beyond aggregate bytes = %v, want evidence fault", err)
	}
}

func TestTaskLifetimeLaunchInventoryRefusesGapsAndMalformedNames(t *testing.T) {
	tests := []struct {
		name      string
		sequences []uint64
		extra     string
		want      error
	}{
		{name: "gap before later record", sequences: []uint64{1, 3}, want: taskfault.ErrIdentityMismatch},
		{name: "missing first", sequences: []uint64{2}, want: taskfault.ErrIdentityMismatch},
		{name: "malformed sequence", sequences: []uint64{1}, extra: "0000000000000000000x" + ".launch.json", want: taskfault.ErrIdentityMismatch},
		{name: "short sequence", sequences: []uint64{1}, extra: "2" + ".launch.json", want: taskfault.ErrIdentityMismatch},
		{name: "overflow", sequences: []uint64{1}, extra: "99999999999999999999" + ".launch.json", want: taskfault.ErrIdentityMismatch},
		{name: "zero", sequences: []uint64{1}, extra: launchinventory.TaskName(0), want: task.ErrEvidenceFault},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			td, digest := registeredCapacityTask(t)
			for _, sequence := range test.sequences {
				seedTaskLaunch(t, td, digest, sequence, "native:start")
			}
			if test.extra != "" {
				seedTaskLaunchFile(t, td, test.extra, nil)
			}
			if _, err := td.ReadLifetimeLaunches(); !errors.Is(err, test.want) {
				t.Fatalf("read error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestTaskLifetimeLaunchInventoryKeepsContextAndDirectoryFaults(t *testing.T) {
	td, digest := registeredCapacityTask(t)
	seedTaskLaunch(t, td, digest, 1, "native:start")
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := td.ReadLifetimeLaunchesContext(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled read = %v, want context.Canceled", err)
	}
	directory := filepath.Join(td.Dir, lifetimepath.Directory)
	moved := directory + ".moved"
	testassert.Must(t, os.Rename(directory, moved))
	testassert.Must(t, os.Symlink(moved, directory))
	_, refusal, err := td.store.readLifetimeLaunchInventory(context.Background(), directory, launchinventory.Task())
	if refusal != nil || err == nil || task.RecordAbsent(err) {
		t.Fatalf("symlinked lifetime directory = %v, %v; want a non-absent fault and no refusal", refusal, err)
	}
}

func newCapacityControlLifetime(t testing.TB) (*ControlDir, *ControlLifetime) {
	t.Helper()
	store, err := InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Errorf("close store: %v", closeErr)
		}
	})
	return openCapacityControlLifetime(t, store, strings.Repeat("c", 32))
}

func openCapacityControlLifetime(t testing.TB, store *Store, operationID string) (*ControlDir, *ControlLifetime) {
	t.Helper()
	control, err := store.OpenWorkspaceOperation(context.Background(), operationID, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := control.Close(); closeErr != nil {
			t.Errorf("close control: %v", closeErr)
		}
	})
	deadline := time.Now().Add(time.Hour).UTC()
	lifetime, err := NewControlLifetime(control, store.RootID, operationID, lifetimerecord.LifetimeOwnerWorkspace, taskdigest.ComputeSHA256([]byte("capacity-owner")), deadline)
	if err != nil {
		t.Fatal(err)
	}
	return control, lifetime
}

func registerCapacityControlLifetime(ctx context.Context, t testing.TB, lifetime *ControlLifetime) string {
	t.Helper()
	deadline := lifetime.identity.Deadline
	if _, err := lifetime.RecordLifetimeIntentContext(ctx, lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "control-capacity-plan", BootID: "control-boot", Deadline: deadline,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := lifetime.RecordLifetimeRegistrationContext(ctx, lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID: "control-capacity-group", BootID: "control-boot", Deadline: deadline,
	}); err != nil {
		t.Fatal(err)
	}
	digest, err := lifetime.LifetimeRegistrationDigestContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return digest
}

func TestControlLifetimeLaunchesPersistBeyondFormerLimit(t *testing.T) {
	_, lifetime := newCapacityControlLifetime(t)
	ctx := scenario.Context(t)
	registerCapacityControlLifetime(ctx, t, lifetime)
	count := uint64(formerLaunchLimit + 6)
	for sequence := uint64(1); sequence <= count; sequence++ {
		if _, err := lifetime.RecordLifetimeLaunchContext(ctx, lifetimefacts.LifetimeLaunchFacts{Sequence: sequence, PID: 1000 + int(sequence), ProcessStart: fmt.Sprintf("control-start-%d", sequence), PGID: 1000 + int(sequence)}); err != nil {
			t.Fatalf("record launch %d: %v", sequence, err)
		}
	}
	launches, err := lifetime.ReadLifetimeLaunchesContext(ctx)
	testassert.Must(t, err)
	termination, err := lifetime.RecordLifetimeTerminationContext(ctx, lifetimerecord.LifetimeTerminationRecovery)
	testassert.Must(t, err)
	digest, err := launchset.LifetimeLaunchSetDigest(launches)
	testassert.Must(t, err)
	if uint64(len(launches)) != count || termination.LaunchCount != count || termination.LaunchSetSHA256 != digest {
		t.Fatalf("launches = %d, termination = %d %s, want %d %s", len(launches), termination.LaunchCount, termination.LaunchSetSHA256, count, digest)
	}
}

func putCapacityControlLaunch(t testing.TB, control *ControlDir, record lifetimerecord.LifetimeLaunchRecord, fileSequence uint64) {
	t.Helper()
	created, err := control.Put(controlpath.LaunchName(fileSequence), record)
	if err != nil || !created {
		t.Fatalf("seed control launch %d: created=%v err=%v", fileSequence, created, err)
	}
}

func controlCapacityLaunch(lifetime *ControlLifetime, digest string, sequence uint64) lifetimerecord.LifetimeLaunchRecord {
	return lifetimerecord.LifetimeLaunchRecord{
		SchemaVersion: task.SchemaVersion, RootID: lifetime.identity.RootID, TaskID: lifetime.identity.OperationID,
		RegistrationSHA256: digest, Sequence: sequence, PID: 1000 + int(sequence),
		ProcessStart: "control-start", PGID: 1000 + int(sequence), StartedAt: persisttime.Timestamp(),
	}
}

// The orphan fence inventories every launch name: a record beyond the former
// 64-slot scan still refuses a fresh intent, and a name beyond the namespace
// is a fault rather than "no launch".
func TestControlLifetimeOrphanFenceSeesEveryInventoriedLaunch(t *testing.T) {
	t.Run("beyond former scan", func(t *testing.T) {
		control, lifetime := newCapacityControlLifetime(t)
		putCapacityControlLaunch(t, control, controlCapacityLaunch(lifetime, taskdigest.ComputeSHA256([]byte("orphan")), 100), 100)
		err := recordCapacityIntent(lifetime)
		if !errors.Is(err, task.ErrAlreadyStarted) {
			t.Fatalf("intent over orphaned launch 100 = %v, want ErrAlreadyStarted", err)
		}
	})
	t.Run("beyond namespace", func(t *testing.T) {
		control, lifetime := newCapacityControlLifetime(t)
		beyond := launchset.MaxLifetimeLaunches + 1
		putCapacityControlLaunch(t, control, controlCapacityLaunch(lifetime, taskdigest.ComputeSHA256([]byte("orphan")), beyond), beyond)
		err := recordCapacityIntent(lifetime)
		if !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, task.ErrAlreadyStarted) {
			t.Fatalf("intent over launch beyond namespace = %v, want evidence fault", err)
		}
	})
}

func recordCapacityIntent(lifetime *ControlLifetime) error {
	_, err := lifetime.RecordLifetimeIntentContext(context.Background(), lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "control-capacity-plan", BootID: "control-boot", Deadline: lifetime.identity.Deadline,
	})
	return err
}

// Canonical verification precedes capacity accounting: a decodable but
// non-canonical record keeps Verify's identity instead of being counted.
func TestControlLifetimeLaunchVerifyPrecedesCapacity(t *testing.T) {
	for name, mutate := range map[string]func([]byte) []byte{
		"extra whitespace": func(data []byte) []byte { return append([]byte(" "), data...) },
		"invalid utf8": func(data []byte) []byte {
			return []byte(strings.Replace(string(data), "control-start", "control-\xffstart", 1))
		},
	} {
		t.Run(name, func(t *testing.T) {
			control, lifetime := newCapacityControlLifetime(t)
			digest := registerCapacityControlLifetime(context.Background(), t, lifetime)
			data, err := controlrecord.MarshalCanonical(controlCapacityLaunch(lifetime, digest, 1))
			testassert.Must(t, err)
			path := filepath.Join(control.dir, controlpath.LaunchName(1))
			testassert.Must(t, os.WriteFile(path, mutate(data), 0o600))
			if _, err = lifetime.ReadLifetimeLaunches(); !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("non-canonical launch = %v, want Verify evidence fault", err)
			}
		})
	}
}

func TestControlLifetimeLaunchInventoryRefusesGapAfterLaterRecord(t *testing.T) {
	control, lifetime := newCapacityControlLifetime(t)
	digest := registerCapacityControlLifetime(context.Background(), t, lifetime)
	putCapacityControlLaunch(t, control, controlCapacityLaunch(lifetime, digest, 1), 1)
	putCapacityControlLaunch(t, control, controlCapacityLaunch(lifetime, digest, 3), 3)
	if _, err := lifetime.ReadLifetimeLaunches(); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("gap read = %v, want identity mismatch", err)
	}
	if _, err := lifetime.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{Sequence: 2, PID: 1002, ProcessStart: "control-start", PGID: 1002}); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("write into gap = %v, want identity mismatch", err)
	}
}

// The control writer adds a candidate once to the capacity its set reader
// accumulated: an idempotent rerecord at the exact byte limit is not counted
// twice, and a new record beyond it is refused before publication.
func TestControlLifetimeLaunchesEnforceAggregateBytesOnce(t *testing.T) {
	control, lifetime := newCapacityControlLifetime(t)
	digest := registerCapacityControlLifetime(context.Background(), t, lifetime)
	startedAt := persisttime.Timestamp()
	for sequence := uint64(1); sequence <= formerLaunchLimit; sequence++ {
		record := controlCapacityLaunch(lifetime, digest, sequence)
		record.StartedAt = startedAt
		base, err := controlrecord.MarshalCanonical(record)
		testassert.Must(t, err)
		record.ProcessStart += strings.Repeat("x", controlrecord.MaxControlRecordSize-len(base))
		data, err := controlrecord.MarshalCanonical(record)
		testassert.Must(t, err)
		if len(data) != controlrecord.MaxControlRecordSize {
			t.Fatalf("seed record size = %d, want %d", len(data), controlrecord.MaxControlRecordSize)
		}
		testassert.Must(t, os.WriteFile(filepath.Join(control.dir, controlpath.LaunchName(sequence)), data, 0o600))
	}
	launches, err := lifetime.ReadLifetimeLaunches()
	testassert.Must(t, err)
	last := launches[formerLaunchLimit-1]
	winner, err := lifetime.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{Sequence: last.Sequence, PID: last.PID, ProcessStart: last.ProcessStart, PGID: last.PGID})
	if err != nil || winner.StartedAt != last.StartedAt {
		t.Fatalf("idempotent rerecord at the byte limit = %v, %v; want the existing winner", winner, err)
	}
	next := uint64(formerLaunchLimit + 1)
	_, err = lifetime.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{Sequence: next, PID: 2000, ProcessStart: "control-start", PGID: 2000})
	if !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("write beyond aggregate bytes = %v, want evidence fault", err)
	}
	if _, statErr := os.Stat(filepath.Join(control.dir, controlpath.LaunchName(next))); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("refused launch record was published: %v", statErr)
	}
}

// These benchmarks record measurements, not timing assertions: the inventory
// reads only the records that exist, so an empty or short set does not pay
// for the 4096-launch namespace. The expected-records metric is the semantic
// record count each operation must read; taskdir has no read hook, so actual
// read attempts are not instrumented.

func BenchmarkTaskLifetimeLaunchRead(b *testing.B) {
	for _, count := range []uint64{1, 32, 64} {
		b.Run(fmt.Sprintf("records=%d", count), func(b *testing.B) {
			td, digest := registeredCapacityTask(b)
			for sequence := uint64(1); sequence <= count; sequence++ {
				seedTaskLaunch(b, td, digest, sequence, "native:start")
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				launches, err := td.ReadLifetimeLaunches()
				if err != nil || uint64(len(launches)) != count {
					b.Fatalf("read = %d, %v", len(launches), err)
				}
			}
			b.ReportMetric(float64(count), "expected-records/op")
		})
	}
}

func BenchmarkControlLifetimeLaunchRead(b *testing.B) {
	for _, count := range []uint64{1, 32, 64} {
		b.Run(fmt.Sprintf("records=%d", count), func(b *testing.B) {
			control, lifetime := newCapacityControlLifetime(b)
			digest := registerCapacityControlLifetime(context.Background(), b, lifetime)
			for sequence := uint64(1); sequence <= count; sequence++ {
				putCapacityControlLaunch(b, control, controlCapacityLaunch(lifetime, digest, sequence), sequence)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				launches, err := lifetime.ReadLifetimeLaunches()
				if err != nil || uint64(len(launches)) != count {
					b.Fatalf("read = %d, %v", len(launches), err)
				}
			}
			b.ReportMetric(float64(count), "expected-records/op")
		})
	}
}

// BenchmarkControlLifetimeEmptyInventory200Stores inventories 200 independent
// operation stores holding no launches, as the orphan fence does.
func BenchmarkControlLifetimeEmptyInventory200Stores(b *testing.B) {
	const stores = 200
	store, err := InitStore(b.TempDir() + "/state")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			b.Errorf("close store: %v", closeErr)
		}
	})
	lifetimes := make([]*ControlLifetime, 0, stores)
	for index := range stores {
		_, lifetime := openCapacityControlLifetime(b, store, fmt.Sprintf("%032x", index+1))
		lifetimes = append(lifetimes, lifetime)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for _, lifetime := range lifetimes {
			err = withControlLifetimeTransactionContext(context.Background(), lifetime.control, func(tx *ControlTransaction) error {
				sequences, refusal, inventoryErr := tx.lifetimeLaunchSequences()
				inventoryErr = errors.Join(refusal, inventoryErr)
				if inventoryErr == nil && len(sequences) != 0 {
					inventoryErr = fmt.Errorf("empty store inventoried %d launches", len(sequences))
				}
				return inventoryErr
			})
			if err != nil {
				b.Fatal(err)
			}
		}
	}
	b.ReportMetric(0, "expected-records/op")
	b.ReportMetric(stores, "stores/op")
}

// BenchmarkControlLifetimeLaunchReadConcurrent200Stores reads populated launch
// sets from 200 independent stores at once, each through its own rooted
// control transaction, canonical Verify and the production fallback deadline.
// Setup, including seeding valid canonical records, is outside the timer.
func BenchmarkControlLifetimeLaunchReadConcurrent200Stores(b *testing.B) {
	const stores = 200
	for _, count := range []uint64{1, 32, 64} {
		b.Run(fmt.Sprintf("records=%d", count), func(b *testing.B) {
			lifetimes := make([]*ControlLifetime, 0, stores)
			for range stores {
				control, lifetime := newCapacityControlLifetime(b)
				digest := registerCapacityControlLifetime(context.Background(), b, lifetime)
				for sequence := uint64(1); sequence <= count; sequence++ {
					seedCapacityControlLaunch(b, control, controlCapacityLaunch(lifetime, digest, sequence))
				}
				lifetimes = append(lifetimes, lifetime)
			}
			var slowest time.Duration
			deadlineFailures := 0
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				result := readConcurrentControlLaunches(lifetimes, count)
				if result.err != nil {
					b.Fatal(result.err)
				}
				slowest = max(slowest, result.slowest)
				deadlineFailures += result.deadlineFailures
			}
			b.ReportMetric(float64(slowest.Milliseconds()), "slowest-store-ms")
			b.ReportMetric(float64(deadlineFailures), "deadline-failures")
			b.ReportMetric(float64(stores*count), "expected-records/op")
			b.ReportMetric(stores, "stores/op")
		})
	}
}

type concurrentLaunchReadResult struct {
	slowest          time.Duration
	deadlineFailures int
	err              error
}

func readConcurrentControlLaunches(lifetimes []*ControlLifetime, count uint64) concurrentLaunchReadResult {
	var (
		mu     sync.Mutex
		result concurrentLaunchReadResult
		ready  sync.WaitGroup
		done   sync.WaitGroup
	)
	start := make(chan struct{})
	for _, lifetime := range lifetimes {
		ready.Add(1)
		done.Go(func() {
			ready.Done()
			<-start
			began := time.Now()
			launches, err := lifetime.ReadLifetimeLaunchesContext(context.Background())
			elapsed := time.Since(began)
			mu.Lock()
			defer mu.Unlock()
			result.slowest = max(result.slowest, elapsed)
			switch {
			case errors.Is(err, context.DeadlineExceeded):
				result.deadlineFailures++
			case err != nil:
				result.err = errors.Join(result.err, err)
			case uint64(len(launches)) != count:
				result.err = errors.Join(result.err, fmt.Errorf("read %d launches, want %d", len(launches), count))
			}
		})
	}
	ready.Wait()
	close(start)
	done.Wait()
	return result
}

// seedCapacityControlLaunch writes one valid canonical record without the
// durable writer; readers still verify its exact bytes and directory barrier.
func seedCapacityControlLaunch(b *testing.B, control *ControlDir, record lifetimerecord.LifetimeLaunchRecord) {
	b.Helper()
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		b.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(control.dir, controlpath.LaunchName(record.Sequence)), data, 0o600); err != nil {
		b.Fatal(err)
	}
}

// The append benchmarks measure the durable writer from a fresh owner each
// iteration: setup and cleanup are outside the timer. They use only APIs
// that predate the capacity change, so the same file measures the baseline.
func BenchmarkTaskLifetimeLaunchAppend(b *testing.B) {
	for _, count := range []uint64{1, 32, 64, 70} {
		b.Run(fmt.Sprintf("launches=%d", count), func(b *testing.B) {
			skipBeyondLaunchLimit(b, count)
			b.ReportAllocs()
			for range b.N {
				b.StopTimer()
				td, _ := registeredCapacityTask(b)
				b.StartTimer()
				for sequence := uint64(1); sequence <= count; sequence++ {
					if _, err := td.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{Sequence: sequence, PID: 1000 + int(sequence), ProcessStart: "native:start", PGID: 1000 + int(sequence)}); err != nil {
						b.Fatalf("append %d: %v", sequence, err)
					}
				}
			}
			b.ReportMetric(float64(count), "launches/op")
		})
	}
}

func BenchmarkControlLifetimeLaunchAppend(b *testing.B) {
	for _, count := range []uint64{1, 32, 64, 70} {
		b.Run(fmt.Sprintf("launches=%d", count), func(b *testing.B) {
			skipBeyondLaunchLimit(b, count)
			b.ReportAllocs()
			barriers := 0
			for range b.N {
				b.StopTimer()
				control, lifetime := newCapacityControlLifetime(b)
				registerCapacityControlLifetime(context.Background(), b, lifetime)
				counter := &directoryBarrierCounter{}
				control.store.SetFaultInjector(counter)
				b.StartTimer()
				for sequence := uint64(1); sequence <= count; sequence++ {
					if _, err := lifetime.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{Sequence: sequence, PID: 1000 + int(sequence), ProcessStart: "control-start", PGID: 1000 + int(sequence)}); err != nil {
						b.Fatalf("append %d: %v", sequence, err)
					}
				}
				barriers += counter.count()
			}
			b.ReportMetric(float64(barriers)/float64(b.N), "dir-barriers/op")
			b.ReportMetric(float64(count), "launches/op")
		})
	}
}

func skipBeyondLaunchLimit(b *testing.B, count uint64) {
	b.Helper()
	if count > launchset.MaxLifetimeLaunches {
		b.Skipf("%d launches exceed this source's %d-launch limit", count, launchset.MaxLifetimeLaunches)
	}
}

// directoryBarrierCounter counts actual directory barriers through the
// store's existing fault-injection hooks without changing their outcome.
type directoryBarrierCounter struct {
	faultfixture.BaseFaultInjector
	barriers int
}

func (c *directoryBarrierCounter) OnDirBarrier(string) error {
	c.barriers++
	return nil
}

func (c *directoryBarrierCounter) OnParentDirBarrier(string) error {
	c.barriers++
	return nil
}

func (c *directoryBarrierCounter) count() int {
	return c.barriers
}

// A launch the inventory lists but that vanished before its open is an
// evidence fault in every store, never an absent launch set: otherwise a
// workerless Wait could validate against an apparently empty set beside a
// durable launch. Interrupted and other read errors keep their own class.
func TestMissingInventoriedLifetimeLaunchIsNeverAbsent(t *testing.T) {
	missing := fmt.Errorf("open launch: %w", os.ErrNotExist)
	if err := launchinventory.Missing("00000000000000000002.launch.json", missing); task.RecordAbsent(err) || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("missing listed launch = %v, want an evidence fault that is not absence", err)
	}
	for _, other := range []error{
		errors.Join(os.ErrNotExist, context.DeadlineExceeded),
		taskfault.ErrIdentityMismatch,
	} {
		if err := launchinventory.Missing("00000000000000000002.launch.json", other); !errors.Is(err, other) || errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("non-absence read error = %v, want its own class unchanged: %v", err, other)
		}
	}
}

// A terminated lifetime refuses every later launch for good, so the refusal
// proves the termination first.
func TestLaunchRefusalProvesTheTerminationItRestsOn(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := handoffTask(t, s)
	closeObservedLifetime(t, td)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, owner.Release()) }()
	launch := func() (*lifetimerecord.LifetimeLaunchRecord, error) {
		return td.RecordLifetimeLaunchContext(t.Context(), lifetimefacts.LifetimeLaunchFacts{Sequence: 1})
	}

	s.SetFaultInjector(prooffixture.FailRecords(filepath.Join(td.Dir, lifetimepath.Directory)))
	record, err := launch()
	s.SetFaultInjector(nil)
	if record != nil || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("launch over an unproven termination = %v, %v; want uncertain durability only", record, err)
	}
	if record, err = launch(); record != nil || !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("launch after the proof succeeds = %v, %v; want %v", record, err, task.ErrTerminalTask)
	}
}
