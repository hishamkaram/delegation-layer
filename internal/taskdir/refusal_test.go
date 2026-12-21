package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	stopfacts "github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stopinventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/submitfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

func TestPreparedUserStopRefusesEveryFreshTaskLaunch(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
	_, meta, err := td.PreparedRecords()
	testassert.Must(t, err)
	permit, err := td.PrepareStop(strings.Repeat("d", 32), "user", time.Time{})
	testassert.Must(t, err)
	request, err := permit.Request()
	testassert.Must(t, err)
	testassert.Must(t, permit.Consume())
	testassert.Must(t, permit.Release())
	if request.NumericTaskID != nil || request.Supervisor != meta.SupervisorConfig {
		t.Fatalf("unsubmitted cancellation fabricated a target: %+v", request)
	}
	if _, err = td.PrepareSubmission(meta.SupervisorConfig); !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("submission after user stop = %v", err)
	}
	if _, err = td.PrepareStart(0); !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("provider start after user stop = %v", err)
	}
	if _, err = td.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "late-task-plan", BootID: "late-boot", Deadline: time.Now().Add(time.Hour)}); !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("scope intent after user stop = %v", err)
	}
	proven, err := td.ProveUnlaunchedTaskContext(t.Context())
	testassert.Must(t, err)
	if !proven {
		t.Fatal("durably refused task with no native or provider start facts was not recognized")
	}
	for _, name := range []string{"provider.start", "provider.exit", "outcome.json", filepath.Join(lifetimepath.Directory, lifetimepath.IntentName), filepath.Join(lifetimepath.Directory, lifetimepath.TerminationName), filepath.Join(lifetimepath.Directory, lifetimepath.WorkerWaitName)} {
		if _, err = os.Lstat(filepath.Join(td.Dir, name)); !os.IsNotExist(err) {
			t.Fatalf("unlaunched proof fabricated %s: %v", name, err)
		}
	}
}

func TestObservedUserStopRemainsARefusal(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	id := strings.Repeat("d", 32)
	permit, err := td.PrepareStop(id, "user", time.Time{})
	testassert.Must(t, err)
	testassert.Must(t, permit.Consume())
	testassert.Must(t, permit.Release())
	testassert.Must(t, td.RecordStopObservationContext(t.Context(), id, stopfacts.StopObservationFacts{NumericTaskID: 7, State: "ended", Terminated: true}))
	requested, err := td.UserStopRequestedContext(t.Context())
	testassert.Must(t, err)
	refused, err := td.TaskLaunchRefusedContext(t.Context())
	testassert.Must(t, err)
	if !requested || !refused {
		t.Fatal("observing a user stop revoked its launch refusal")
	}
}

func TestUnlaunchedTaskProofRequiresDurableRefusalAndIdleOwner(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	proven, err := td.ProveUnlaunchedTaskContext(t.Context())
	testassert.Must(t, err)
	if proven {
		t.Fatal("absence of native records alone authorized task closure")
	}
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, owner.Release()) })
	proven, err = td.ProveUnlaunchedTaskContext(t.Context())
	testassert.Must(t, err)
	if proven {
		t.Fatal("active lifetime owner authorized task closure")
	}
}

type refusalBarrierFault struct {
	faultfixture.BaseFaultInjector

	target string
}

func (f *refusalBarrierFault) OnPostLinkDirBarrier(path string) error {
	if path == f.target {
		return errors.New("injected refusal record barrier failure")
	}
	return nil
}

// A launch refusal grants terminal authority only from a durable record: a
// stop request visible before its directory barrier is acknowledged first,
// and a failed acknowledgement is reported as uncertain durability.
func TestLaunchRefusalAcknowledgesItsStopRequest(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
	id := strings.Repeat("d", 32)
	permit, err := td.PrepareStop(id, "user", time.Time{})
	testassert.Must(t, err)
	testassert.Must(t, permit.Consume())
	testassert.Must(t, permit.Release())

	store.SetFaultInjector(&refusalBarrierFault{target: filepath.Join(td.Dir, "stop", id+stopinventory.RequestSuffix)})
	refused, err := td.TaskLaunchRefusedContext(t.Context())
	store.SetFaultInjector(nil)
	if refused || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("refusal over an unacknowledged stop request = %v, %v; want uncertain durability", refused, err)
	}
	refused, err = td.TaskLaunchRefusedContext(t.Context())
	if err != nil || !refused {
		t.Fatalf("refusal over an acknowledged stop request = %v, %v; want refused", refused, err)
	}
}

func checkStopRefusal(t *testing.T, td *TaskDir, dir string, want error, read func() error) {
	t.Helper()
	checkStopProofPath(t, td, []string{dir}, want, read)
}

func checkStopProofPath(t *testing.T, td *TaskDir, dirs []string, want error, read func() error) {
	t.Helper()
	probe := &prooffixture.DirectoryTrace{}
	td.store.SetFaultInjector(probe)
	defer td.store.SetFaultInjector(nil)
	probe.RequireRefusal(t, dirs, want, read)
}

func TestMissingOutcomeDependencyCannotBeTaskAbsence(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, fixtureStore.RootID, fixtureStore.CreateTask)
	executionfixture.Seal(t, td)
	outcome := executionfixture.Collect(t, td.Collect)
	for _, name := range []string{outcome.Payload.Basename, filepath.Join("raw", "stdout")} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(td.Dir, name)
			original := testfiles.Read(t, path)
			testassert.Must(t, os.Remove(path))
			probe := &prooffixture.EveryProofFault{}
			td.store.SetFaultInjector(probe)
			inspection, err := td.Inspect()
			td.store.SetFaultInjector(nil)
			if inspection.Terminal() || !errors.Is(err, os.ErrNotExist) || !errors.Is(err, task.ErrInvariantFault) || task.RecordAbsent(err) || len(probe.Proofs()) != 0 {
				t.Fatalf("outcome inspection = %v, proofs = %v", err, probe.Proofs())
			}
			checkStopRefusal(t, td, td.Dir, task.ErrEvidenceFault, func() error {
				refused, readErr := td.TaskLaunchRefusedContext(t.Context())
				if refused || task.RecordAbsent(readErr) || (errors.Is(readErr, task.ErrEvidenceFault) && !errors.Is(readErr, os.ErrNotExist)) {
					t.Errorf("missing dependency: refused = %v, absent = %v, err = %v", refused, task.RecordAbsent(readErr), readErr)
				}
				return readErr
			})
			testfiles.Write(t, path, original)
			if refused, restoredErr := td.TaskLaunchRefusedContext(t.Context()); restoredErr != nil || !refused {
				t.Fatalf("restored dependency: refused = %v, err = %v", refused, restoredErr)
			}
		})
	}
}

func TestMalformedRecordRefusalRequiresItsOwnDirectory(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop bool
		want error
	}{
		{"outcome decode", false, controlrecord.ErrDuplicateKey},
		{"outcome schema", false, taskfault.ErrUnsupportedSchema},
		{"request decode", true, controlrecord.ErrDuplicateKey},
		{"request schema", true, taskfault.ErrUnsupportedSchema},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixtureStore := storefixture.Open(t, InitStore)
			td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
			id := strings.Repeat("b", 32)
			path := malformedRefusalRecord(t, td, id, tc.stop, tc.want)
			data := testfiles.Read(t, path)
			dir := filepath.Dir(path)
			checkUnlaunchedRefusal(t, td, dir, tc.want)
			checkLaunchRefusal(t, td, dir, tc.want)
			checkStopRefusal(t, td, dir, tc.want, func() error {
				permit, stopErr := td.PrepareStop(id, "user", time.Time{})
				if permit != nil {
					t.Fatalf("granted stop over malformed evidence: %v", permit.Release())
				}
				return stopErr
			})
			if tc.stop {
				checkStopReaders(t, td, dir, tc.want)
			} else {
				testfiles.RequireAbsent(t, filepath.Join(td.Dir, "stop", id+stopinventory.RequestSuffix))
			}
			testfiles.RequireAbsent(t, filepath.Join(td.Dir, "provider.start"))
			if string(testfiles.Read(t, path)) != string(data) {
				t.Fatal("attempt replaced the malformed record")
			}
		})
	}
}

func checkUnlaunchedRefusal(t *testing.T, td *TaskDir, dir string, want error) {
	t.Helper()
	// Initialize the lifetime lock before injecting the read-side fault.
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	testassert.Must(t, owner.Release())
	probe := &prooffixture.EveryProofFault{}
	td.store.SetFaultInjector(probe)
	proven, digest, err := td.ReadUnlaunchedTaskReferenceContext(t.Context())
	td.store.SetFaultInjector(nil)
	if proven || digest != "" || !errors.Is(err, want) || len(probe.Proofs()) != 0 {
		t.Fatalf("passive settlement = %v %q %v, proofs = %v", proven, digest, err, probe.Proofs())
	}
	checkStopRefusal(t, td, dir, want, func() error {
		ok, ref, settleErr := td.ProveUnlaunchedTaskReferenceContext(t.Context())
		if ok || ref != "" {
			t.Fatalf("settled over malformed evidence: %v %q", ok, ref)
		}
		return settleErr
	})
}

func malformedRefusalRecord(t *testing.T, td *TaskDir, id string, stop bool, want error) string {
	t.Helper()
	data := []byte(`{"k":1,"k":2}`)
	path := filepath.Join(td.Dir, "outcome.json")
	if stop {
		permit, err := td.PrepareStop(id, "user", time.Time{})
		testassert.Must(t, err)
		request, err := permit.Request()
		testassert.Must(t, errors.Join(err, permit.Release()))
		path = filepath.Join(td.Dir, "stop", id+stopinventory.RequestSuffix)
		if errors.Is(want, taskfault.ErrUnsupportedSchema) {
			request.SchemaVersion++
			data, err = controlrecord.MarshalCanonical(request)
			testassert.Must(t, err)
		}
	} else if errors.Is(want, taskfault.ErrUnsupportedSchema) {
		fixtureStore := storefixture.Open(t, InitStore)
		source := taskfixture.Prepared(t, fixtureStore.RootID, fixtureStore.CreateTask)
		publishedRetirementTask(t, source)
		var outcome taskoutcome.OutcomeRecord
		testassert.Must(t, controlrecord.DecodeStrict(testfiles.Read(t, filepath.Join(source.Dir, "outcome.json")), &outcome))
		outcome.SchemaVersion++
		encoded, err := controlrecord.MarshalCanonical(outcome)
		testassert.Must(t, err)
		data = encoded
	}
	testfiles.Write(t, path, data)
	return path
}

func checkLaunchRefusal(t *testing.T, td *TaskDir, dir string, want error) {
	t.Helper()
	_, meta, err := td.PreparedRecords()
	testassert.Must(t, err)
	checkStopRefusal(t, td, dir, want, func() error {
		permit, reserveErr := td.ReserveSubmissionContext(t.Context(), meta.SupervisorConfig)
		if permit != nil {
			t.Fatalf("granted submission over malformed evidence: %v", permit.Release())
		}
		return reserveErr
	})
	// Start is already fenced by outcome presence, before content validation.
	if dir == td.Dir {
		want = task.ErrAlreadyStarted
	}
	checkStopRefusal(t, td, dir, want, func() error {
		permit, startErr := td.PrepareStart(0)
		if permit != nil {
			t.Fatalf("granted start over malformed evidence: %v", permit.Release())
		}
		return startErr
	})
}

func checkStopReaders(t *testing.T, td *TaskDir, dir string, want error) {
	t.Helper()
	probe := &prooffixture.EveryProofFault{}
	td.store.SetFaultInjector(probe)
	_, reportErr := td.ReadStopRecords()
	requested, userErr := td.UserStopRequestedContext(t.Context())
	td.store.SetFaultInjector(nil)
	if requested || !errors.Is(reportErr, want) || !errors.Is(userErr, want) || len(probe.Proofs()) != 0 {
		t.Fatalf("passive stops = %v %v %v, proofs = %v", reportErr, requested, userErr, probe.Proofs())
	}
	checkStopRefusal(t, td, dir, want, func() error {
		records, err := td.ReadDurableStopRecordsContext(t.Context())
		if len(records) != 0 {
			t.Fatalf("returned malformed stop records: %v", records)
		}
		return err
	})
	checkStopRefusal(t, td, dir, want, func() error {
		ok, err := td.ProveUserStopRequestedContext(t.Context())
		if ok {
			t.Fatal("terminated over a malformed user stop")
		}
		return err
	})
}

// A no-follow refusal grants neither stop authority nor a directory proof.
func TestOutcomeSymlinkIsNotAReadWinner(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, fixtureStore.RootID, fixtureStore.CreateTask)
	executionfixture.Seal(t, td)
	executionfixture.Collect(t, td.Collect)
	path := filepath.Join(td.Dir, "outcome.json")
	testassert.Must(t, os.Rename(path, path+".original"))
	testassert.Must(t, os.Symlink(path+".original", path))
	id := strings.Repeat("c", 32)
	probe := &prooffixture.DirectoryTrace{Fail: syscall.EIO}
	td.store.SetFaultInjector(probe)
	t.Cleanup(func() { td.store.SetFaultInjector(nil) })
	refused, err := td.TaskLaunchRefusedContext(t.Context())
	if refused || !errors.Is(err, syscall.ELOOP) || errors.Is(err, prooferr.ErrUncertainDurability) || len(probe.Dirs) != 0 {
		t.Errorf("launch refusal=%v, err=%v, proofs=%v", refused, err, probe.Dirs)
	}
	for _, fail := range []error{syscall.EIO, nil} {
		probe.Fail, probe.Dirs = fail, nil
		permit, stopErr := td.PrepareStop(id, "user", time.Time{})
		var fact *controlfact.ControlFactError
		if permit != nil || !errors.As(stopErr, &fact) || fact.Name != "outcome.json" || !errors.Is(stopErr, syscall.ELOOP) ||
			errors.Is(stopErr, prooferr.ErrUncertainDurability) || errors.Is(stopErr, task.ErrInvariantFault) || len(probe.Dirs) != 0 {
			t.Errorf("stop over refused symlink: permit release=%v err=%v proofs=%v", permit.Release(), stopErr, probe.Dirs)
		}
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "stop", id+stopinventory.RequestSuffix))
	testassert.Must(t, os.Remove(path))
	testassert.Must(t, os.Rename(path+".original", path))
	checkStopRefusal(t, td, td.Dir, task.ErrTerminalTask, func() error {
		permit, stopErr := td.PrepareStop(id, "user", time.Time{})
		if permit != nil {
			t.Fatalf("granted stop over an outcome: %v", permit.Release())
		}
		return stopErr
	})
}

func TestOutcomeDependencySymlinkRequiresProofOfReadWinner(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, fixtureStore.RootID, fixtureStore.CreateTask)
	executionfixture.Seal(t, td)
	outcome := executionfixture.Collect(t, td.Collect)
	path := filepath.Join(td.Dir, outcome.Payload.Basename)
	testassert.Must(t, os.Rename(path, path+".original"))
	testassert.Must(t, os.Symlink(path+".original", path))
	checkStopRefusal(t, td, td.Dir, task.ErrEvidenceFault, func() error {
		refused, err := td.TaskLaunchRefusedContext(t.Context())
		if refused || errors.Is(err, task.ErrEvidenceFault) && !errors.Is(err, syscall.ELOOP) {
			t.Errorf("dependency symlink: refused=%v err=%v", refused, err)
		}
		return err
	})
	id := strings.Repeat("c", 32)
	checkStopRefusal(t, td, td.Dir, task.ErrEvidenceFault, func() error {
		permit, err := td.PrepareStop(id, "user", time.Time{})
		if permit != nil || errors.Is(err, task.ErrEvidenceFault) && (!errors.Is(err, syscall.ELOOP) || !errors.Is(err, task.ErrInvariantFault)) {
			t.Errorf("dependency symlink: permit release=%v err=%v", permit.Release(), err)
		}
		return err
	})
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "stop", id+stopinventory.RequestSuffix))
	testassert.Must(t, os.Remove(path))
	testassert.Must(t, os.Rename(path+".original", path))
	if refused, err := td.TaskLaunchRefusedContext(t.Context()); !refused || err != nil {
		t.Fatalf("restored dependency: refused=%v err=%v", refused, err)
	}
}

func readOnlyRefusedTask(t *testing.T, store *Store) (*TaskDir, string) {
	t.Helper()
	td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
	permit, err := td.PrepareStop(strings.Repeat("d", 32), "user", time.Time{})
	testassert.Must(t, err)
	request, err := permit.Request()
	testassert.Must(t, err)
	testassert.Must(t, permit.Consume())
	testassert.Must(t, permit.Release())
	data, err := controlrecord.MarshalCanonical(request)
	testassert.Must(t, err)
	return td, taskdigest.ComputeSHA256(data)
}

func TestReadUnlaunchedTaskDoesNotCreateMissingOwner(t *testing.T) {
	for _, refused := range []bool{false, true} {
		t.Run(map[bool]string{false: "prepared", true: "refused-before-settlement"}[refused], func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
			if refused {
				td, _ = readOnlyRefusedTask(t, store)
			}
			before := testfiles.Snapshot(t, store.Root)
			proven, reference, err := td.ReadUnlaunchedTaskReferenceContext(t.Context())
			if err != nil || proven || reference != "" {
				t.Fatalf("missing owner proof = %t, %q, %v", proven, reference, err)
			}
			if after := testfiles.Snapshot(t, store.Root); !reflect.DeepEqual(before, after) {
				t.Fatalf("observation created storage: before %v, after %v", before, after)
			}
			requireMaintenanceReleased(t, store)
		})
	}
}

func TestReadUnlaunchedTaskReusesCanonicalSettledRefusal(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td, expected := readOnlyRefusedTask(t, store)
	// Explicit task settlement owns creating the lifetime lock. The observation
	// below must neither create that inode nor invent another refusal.
	settled, _, err := td.ProveUnlaunchedTaskReferenceContext(t.Context())
	testassert.Must(t, err)
	if !settled {
		t.Fatal("fixture explicit task settlement was not proven")
	}
	before := testfiles.Snapshot(t, store.Root)
	proven, reference, err := td.ReadUnlaunchedTaskReferenceContext(t.Context())
	if err != nil || !proven || reference != expected {
		t.Fatalf("existing settled proof = %t, %q, %v; want %q", proven, reference, err, expected)
	}
	if after := testfiles.Snapshot(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatalf("settled observation changed storage: before %v, after %v", before, after)
	}
	requireMaintenanceReleased(t, store)
}

func TestReadUnlaunchedTaskRequiresIdleOwnerAndRun(t *testing.T) {
	for _, busy := range []string{"owner", "run"} {
		t.Run(busy, func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			td, _ := readOnlyRefusedTask(t, store)
			owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
			testassert.Must(t, err)
			t.Cleanup(func() { testassert.Must(t, owner.Release()) })
			if busy == "run" {
				testassert.Must(t, owner.Release())
				other, openErr := store.OpenTask(td.TaskID)
				testassert.Must(t, openErr)
				t.Cleanup(func() { testassert.Must(t, other.Close()) })
				testassert.Must(t, other.runLock.LockEX(t.Context()))
				t.Cleanup(func() { testassert.Must(t, other.runLock.Unlock()) })
			}
			proven, reference, err := td.ReadUnlaunchedTaskReferenceContext(t.Context())
			if err != nil || proven || reference != "" {
				t.Fatalf("busy %s proof = %t, %q, %v", busy, proven, reference, err)
			}
			if busy == "run" {
				probe, probeErr := ownerlease.Acquire(t.Context(), t, td.TryAcquireLifetimeOwnerContext)
				testassert.Must(t, probeErr)
				testassert.Must(t, probe.Release())
			}
		})
	}
}

func TestReadUnlaunchedTaskRefusesInvalidOwnerInodes(t *testing.T) {
	for _, kind := range []string{"symlink", "unsafe-mode", "directory"} {
		t.Run(kind, func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			td, _ := readOnlyRefusedTask(t, store)
			dir := filepath.Join(td.Dir, lifetimepath.Directory)
			testassert.Must(t, os.Mkdir(dir, 0o700))
			path := filepath.Join(dir, lifetimepath.OwnerLockName)
			switch kind {
			case "symlink":
				testassert.Must(t, os.Symlink(filepath.Join(store.Root, ".maintenance.lock"), path))
			case "unsafe-mode":
				testassert.Must(t, os.WriteFile(path, nil, 0o600))
				testassert.Must(t, os.Chmod(path, 0o644))
			case "directory":
				testassert.Must(t, os.Mkdir(path, 0o700))
			}
			proven, reference, err := td.ReadUnlaunchedTaskReferenceContext(t.Context())
			if err == nil || proven || reference != "" {
				t.Fatalf("invalid %s proof = %t, %q, %v", kind, proven, reference, err)
			}
			requireMaintenanceReleased(t, store)
		})
	}
}

func TestReadUnlaunchedTaskCancellationCreatesNothing(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	before := testfiles.Snapshot(t, store.Root)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	proven, reference, err := td.ReadUnlaunchedTaskReferenceContext(ctx)
	if !errors.Is(err, context.Canceled) || proven || reference != "" {
		t.Fatalf("canceled proof = %t, %q, %v", proven, reference, err)
	}
	if after := testfiles.Snapshot(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatalf("canceled observation changed storage: before %v, after %v", before, after)
	}
	requireMaintenanceReleased(t, store)
}

func prepareReferenceStop(t *testing.T, td *TaskDir) string {
	t.Helper()
	id := strings.Repeat("d", 32)
	permit, err := td.PrepareStop(id, "user", time.Time{})
	testassert.Must(t, err)
	testassert.Must(t, permit.Consume())
	testassert.Must(t, permit.Release())
	record, err := td.ReadStopRequest(id)
	testassert.Must(t, err)
	data, err := controlrecord.MarshalCanonical(record)
	testassert.Must(t, err)
	return taskdigest.ComputeSHA256(data)
}

func TestUnlaunchedReferenceReturnsExistingSubmittedRefusalWithoutFencing(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	want := prepareReferenceStop(t, td)
	for range 2 {
		proven, ref, err := td.ProveUnlaunchedTaskReferenceContext(t.Context())
		if err != nil || !proven || ref != want {
			t.Fatalf("submitted proof = %v, %q, %v; want existing %q", proven, ref, err, want)
		}
	}
	stops, err := td.ReadStopRecords()
	testassert.Must(t, err)
	if len(stops) != 1 || stops[0].Request.Cause != "user" {
		t.Fatalf("nonfencing proof wrote another refusal: %+v", stops)
	}
	for _, name := range []string{"provider.start", "provider.exit", "outcome.json", filepath.Join(lifetimepath.Directory, lifetimepath.TerminationName), filepath.Join(lifetimepath.Directory, lifetimepath.WorkerWaitName)} {
		if _, err = os.Lstat(filepath.Join(td.Dir, name)); !os.IsNotExist(err) {
			t.Fatalf("proof created %s: %v", name, err)
		}
	}
}

func TestUnlaunchedReferenceRetainsReservationForExecutionOrConflictingEvidence(t *testing.T) {
	for _, name := range []string{"raw bytes", "unselected payload", "provider start", "bad prepared identity", "bad refusal"} {
		t.Run(name, func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
			if name == "provider start" {
				permit, err := td.PrepareStart(0)
				testassert.Must(t, err)
				testassert.Must(t, permit.Consume())
				testassert.Must(t, permit.Release())
			}
			prepareReferenceStop(t, td)
			switch name {
			case "raw bytes":
				testassert.Must(t, os.MkdirAll(filepath.Join(td.Dir, "raw"), 0o700))
				testassert.Must(t, os.WriteFile(filepath.Join(td.Dir, "raw", "stdout"), []byte("captured bytes"), 0o600))
			case "unselected payload":
				testassert.Must(t, os.WriteFile(filepath.Join(td.Dir, "result.txt"), []byte("unselected"), 0o600))
			case "bad prepared identity":
				testassert.Must(t, os.WriteFile(filepath.Join(td.Dir, "meta.json"), []byte("{}"), 0o600))
			case "bad refusal":
				testassert.Must(t, os.WriteFile(filepath.Join(td.Dir, "stop", strings.Repeat("d", 32)+stopinventory.RequestSuffix), []byte("{}"), 0o600))
			}
			proven, ref, err := td.ProveUnlaunchedTaskReferenceContext(t.Context())
			if proven || ref != "" {
				t.Fatalf("unsafe evidence granted proof: %v %q %v", proven, ref, err)
			}
			if (name == "bad prepared identity" || name == "bad refusal" || name == "raw bytes") && err == nil {
				t.Fatal("unreadable/invalid evidence lost its error")
			}
		})
	}
}

func TestUnlaunchedReferenceRequiresRefusalFreeOwnersAndValidContext(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
	proven, ref, err := td.ProveUnlaunchedTaskReferenceContext(t.Context())
	if err != nil || proven || ref != "" {
		t.Fatalf("absence without refusal = %v %q %v", proven, ref, err)
	}
	prepareReferenceStop(t, td)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	proven, ref, err = td.ProveUnlaunchedTaskReferenceContext(t.Context())
	testassert.Must(t, owner.Release())
	if err != nil || proven || ref != "" {
		t.Fatalf("held lifetime owner = %v %q %v", proven, ref, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	proven, ref, err = td.ProveUnlaunchedTaskReferenceContext(ctx)
	if proven || ref != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled context = %v %q %v", proven, ref, err)
	}
}

func TestUnlaunchedReferenceDoesNotReturnProofOnUnlockFault(t *testing.T) {
	for _, path := range []string{".run.lock", ".maintenance.lock"} {
		t.Run(path, func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
			prepareReferenceStop(t, td)
			// Injected unlock failure deliberately retains the real lease. This
			// fixture owns both descriptors and releases them after the assertion,
			// before the normal TaskDir/Store cleanup checks their ownership.
			t.Cleanup(func() {
				store.SetFaultInjector(nil)
				testassert.Must(t, td.runLock.Unlock())
				testassert.Must(t, store.maintLock.Unlock())
			})
			injected := errors.New("injected proof unlock failure")
			store.SetFaultInjector(&lifetimeOwnerReleaseFault{failPath: path, failures: []error{injected}})
			proven, ref, err := td.ProveUnlaunchedTaskReferenceContext(t.Context())
			if proven || ref != "" || !errors.Is(err, injected) {
				t.Fatalf("unlock failure granted proof: %v %q %v", proven, ref, err)
			}
		})
	}
}
