package taskdir

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

func TestOversizedSealNeverCommits(t *testing.T) {
	for name, text := range controlfixture.OversizedInputs() {
		t.Run(name, func(t *testing.T) {
			s := storefixture.Open(t, InitStore)
			td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
			permit := executionfixture.Consume(t, td.PrepareStart)
			defer func() { testassert.Must(t, permit.Release()) }()
			testassert.Must(t, td.WriteRawFiles("answer", ""))
			seal, err := td.Seal(exitrecord.InvocationStarted, 0, text, predicateref.FixturePredicateRef())
			if seal != nil || !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
				t.Fatalf("oversized seal committed: seal=%t err=%v", seal != nil, err)
			}
			testfiles.RequireAbsent(t, filepath.Join(td.Dir, "provider.exit"))
			seal, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
			testassert.Must(t, err)
			if seal == nil {
				t.Fatal("bounded seal retry failed")
			}
		})
	}
}

func TestRunnerLeaseReleasedReportsExecutionOwnership(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	start := executionfixture.Consume(t, td.PrepareStart)
	released, err := td.RunnerLeaseReleased()
	testassert.Must(t, err)
	if released {
		t.Fatal("active runner lease was reported as released")
	}
	testassert.Must(t, start.Release())
	released, err = td.RunnerLeaseReleased()
	testassert.Must(t, err)
	if !released {
		t.Fatal("released runner lease was reported as active")
	}
	reader, err := filelease.OpenLockFile(filepath.Join(td.Dir, ".run.lock"), filelease.LockLevelRun)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, reader.Close()) }()
	testassert.Must(t, reader.LockSHNonblocking())
	released, err = td.RunnerLeaseReleased()
	testassert.Must(t, err)
	if !released {
		t.Fatal("another reader was reported as the runner")
	}
}

func TestRunnerOwnershipAndWriterLifetime(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	_, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	if !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("fresh seal %v", err)
	}
	p, err := td.PrepareStart(0)
	testassert.Must(t, err)
	if err = td.WriteRawFiles("unauthorized", ""); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatal(err)
	}
	testassert.Must(t, p.Consume())
	if err = s.Close(); !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("closing active store released maintenance: %v", err)
	}
	testassert.Must(t, td.RecordStarted(1))
	other, err := s.OpenTask(td.TaskID)
	testassert.Must(t, err)
	defer storefixture.Close(t, other)
	_, cleanupErr, err := other.Collect(predicateref.FixturePredicateRef())
	testassert.Must(t, cleanupErr)
	if !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("collection under runner: %v", err)
	}
	if err = other.WriteRawFiles("foreign", ""); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatal(err)
	}
	w, err := td.OpenRawWriter("stdout")
	testassert.Must(t, err)
	_, err = w.Write([]byte("exact\n"))
	testassert.Must(t, err)
	if err = p.Release(); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("release active writer %v", err)
	}
	_, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	if !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("seal active writer %v", err)
	}
	_, err = s.Scavenge()
	if !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("maintenance released by nested RecordStarted staging: %v", err)
	}
	testassert.Must(t, w.Close())
	_, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	testassert.Must(t, err)
	if err = td.WriteRawFiles("late", ""); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatal(err)
	}
	testassert.Must(t, p.Release())
	out := executionfixture.Collect(t, other.Collect)
	if out.Payload.Length != 6 {
		t.Fatalf("payload changed %+v", out.Payload)
	}
}

func TestUnexpectedRawAndCanonicalRetry(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	testassert.Must(t, os.Mkdir(filepath.Join(td.Dir, "raw"), 0o700))
	testfiles.Write(t, filepath.Join(td.Dir, "raw", "stdout"), []byte("preexisting"))
	_, err := td.PrepareStart(0)
	if !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatal(err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "provider.start"))
	if string(testfiles.Read(t, filepath.Join(td.Dir, "raw", "stdout"))) != "preexisting" {
		t.Fatal("raw truncated")
	}
	req, meta, err := td.PreparedRecords()
	testassert.Must(t, err)
	alias := filepath.Join(t.TempDir(), "alias")
	testassert.Must(t, os.Symlink(req.CanonicalCwd, alias))
	req.CanonicalCwd = alias
	meta.CreatedAt = persisttime.Timestamp()
	retry, err := s.CreateTask(td.TaskID, req, []byte("hello brief"), meta)
	testassert.Must(t, err)
	testassert.Must(t, retry.Close())
	if req.CanonicalCwd == alias {
		t.Fatal("alias not normalized")
	}
}

func TestOwnedFinalization(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	out, cleanup, err := td.Finalize(predicateref.FixturePredicateRef())
	testassert.Must(t, cleanup)
	if out != nil || !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatal("fresh handle finalized")
	}
	p := executionfixture.Consume(t, td.PrepareStart)
	w, err := td.OpenRawWriter("stdout")
	testassert.Must(t, err)
	_, err = w.Write([]byte("owned answer"))
	testassert.Must(t, err)
	out, cleanup, err = td.Finalize(predicateref.FixturePredicateRef())
	testassert.Must(t, cleanup)
	if out != nil || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatal("active writer finalized")
	}
	testassert.Must(t, w.Close())
	_, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	testassert.Must(t, err)
	out, cleanup, err = td.Finalize(predicateref.FixturePredicateRef())
	testassert.Must(t, cleanup)
	testassert.Must(t, err)
	if out == nil || out.Payload.SHA256 != taskdigest.ComputeSHA256([]byte("owned answer")) {
		t.Fatal("owned finalize changed answer")
	}
	if _, err = s.Scavenge(); !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("finalization released maintenance: %v", err)
	}
	other, err := s.OpenTask(td.TaskID)
	testassert.Must(t, err)
	defer storefixture.Close(t, other)
	foreign, cleanup, err := other.Finalize(predicateref.FixturePredicateRef())
	testassert.Must(t, cleanup)
	if foreign != nil || !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatal("foreign handle finalized")
	}
	testassert.Must(t, p.Release())
	out, cleanup, err = td.Finalize(predicateref.FixturePredicateRef())
	testassert.Must(t, cleanup)
	if out != nil || !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatal("released handle finalized")
	}
	executionfixture.Collect(t, other.Collect)
}

func TestMissingRawIsEvidenceFaultNotAbsentSeal(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := executionfixture.WithAnswer(t, s.RootID, s.CreateTask, "answer")
	testassert.Must(t, os.Remove(filepath.Join(td.Dir, "raw", "stdout")))
	out, cleanup, err := td.Collect(predicateref.FixturePredicateRef())
	testassert.Must(t, cleanup)
	if out != nil || !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, task.ErrNoSeal) {
		t.Fatalf("lost sealed raw classified as %v", err)
	}
	if _, err = os.Stat(filepath.Join(td.Dir, "provider.exit")); err != nil {
		t.Fatal(err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "outcome.json"))
}

func TestSealRetryRepairsUncertainBarrier(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	p := executionfixture.Consume(t, td.PrepareStart)
	defer func() { testassert.Must(t, p.Release()) }()
	testassert.Must(t, td.WriteRawFiles("answer", ""))
	hook := stagefixture.Track("provider.exit", "post-link")
	s.SetFaultInjector(hook)
	seal, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	if seal != nil || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatal("missing initial uncertain seal")
	}
	original := testfiles.Read(t, filepath.Join(td.Dir, "provider.exit"))
	hook.ClearEvents()
	seal, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	if seal != nil || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatal("same-live-lease retry acknowledged while barrier still fails")
	}
	hook.Recover()
	seal, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	testassert.Must(t, err)
	if seal == nil {
		t.Fatal("missing recovered seal")
	}
	if !slices.Contains(hook.Events(), "post-link:provider.exit") || slices.Contains(hook.Events(), "link:provider.exit") {
		t.Fatalf("retry lacked post-existing seal barrier: %v", hook.Events())
	}
	if string(original) != string(testfiles.Read(t, filepath.Join(td.Dir, "provider.exit"))) {
		t.Fatal("seal retry changed bytes")
	}
}

func TestStartAndSealFaults(t *testing.T) {
	for _, record := range []string{"provider.start", "provider.exit", "provider.started.json"} {
		t.Run(record, func(t *testing.T) {
			testStartSealFault(t, record)
		})
	}
}

func testStartSealFault(t *testing.T, record string) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	if record == "provider.start" {
		s.SetFaultInjector(stagefixture.Track(record, "close"))
		p, err := td.PrepareStart(0)
		if p != nil || err == nil {
			t.Fatal("start close failure granted authority")
		}
		testfiles.RequireAbsent(t, filepath.Join(td.Dir, record))
		return
	}
	p := executionfixture.Consume(t, td.PrepareStart)
	defer func() { testassert.Must(t, p.Release()) }()
	s.SetFaultInjector(stagefixture.Track(record, "link"))
	if record == "provider.started.json" {
		if err := td.RecordStarted(1); err == nil {
			t.Fatal("diagnostic failure ignored")
		}
	} else {
		testassert.Must(t, td.WriteRawFiles("answer", ""))
		seal, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
		if seal != nil || err == nil {
			t.Fatal("seal failure hidden")
		}
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, record))
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "outcome.json"))
}

func TestSealRefusalRequiresAReadRecord(t *testing.T) {
	for _, name := range []string{"provider.exit", filepath.Join("raw", "stdout")} {
		t.Run(name, func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			td := executionfixture.WithAnswer(t, store.RootID, store.CreateTask, "answer\n")
			path := filepath.Join(td.Dir, name)
			testassert.Must(t, os.Rename(path, path+".original"))
			testassert.Must(t, os.Symlink(path+".original", path))
			inspect := func() error {
				got, err := td.InspectDurableContext(t.Context())
				if got != nil {
					t.Error("inspection leaked on a seal error")
				}
				return err
			}
			collect := func() error {
				got, cleanup, err := td.Collect(predicateref.FixturePredicateRef())
				if got != nil || cleanup != nil {
					t.Errorf("collection = %+v, %v", got, cleanup)
				}
				return err
			}
			for _, read := range []func() error{inspect, collect} {
				if name == "provider.exit" {
					checkUnreadSeal(t, store, read)
				} else {
					checkStopRefusal(t, td, td.Dir, task.ErrEvidenceFault, read)
				}
			}
		})
	}
}

func checkUnreadSeal(t *testing.T, store *Store, read func() error) {
	t.Helper()
	probe := &prooffixture.DirectoryTrace{Fail: syscall.EIO}
	store.SetFaultInjector(probe)
	err := read()
	store.SetFaultInjector(nil)
	if !errors.Is(err, syscall.ELOOP) || len(probe.Dirs) != 0 {
		t.Errorf("unread seal = %v, proofs=%v", err, probe.Dirs)
	}
}
