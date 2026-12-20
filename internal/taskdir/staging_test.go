package taskdir

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

func setupStagingTest(t *testing.T) (*Store, string) {
	t.Helper()
	s := storefixture.NewOwner(t, InitStore).Primary()
	testDir := filepath.Join(s.Root, "test-staging")
	if dirErr := os.MkdirAll(testDir, 0o700); dirErr != nil {
		t.Fatal(dirErr)
	}
	return s, testDir
}

func TestStagingWriteFailure(t *testing.T) {
	s, testDir := setupStagingTest(t)

	inj := stagefixture.Inject(stagefixture.Write)
	committed, cleanErr, wErr := s.stageAndCommit(testDir, "test1.json", []byte("data"), inj)
	if cleanErr != nil {
		t.Fatalf("unexpected cleanup error: %v", cleanErr)
	}
	if wErr == nil || committed {
		t.Errorf("expected error on injected write failure, got committed=%v", committed)
	}
	if _, statErr := os.Stat(filepath.Join(testDir, "test1.json")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("dest should not exist on write failure")
	}
}

func TestStagingBarrierFailure(t *testing.T) {
	s, testDir := setupStagingTest(t)

	inj := stagefixture.Inject(stagefixture.Barrier)
	committed, cleanErr, bErr := s.stageAndCommit(testDir, "test2.json", []byte("data"), inj)
	if cleanErr != nil {
		t.Fatalf("unexpected cleanup error: %v", cleanErr)
	}
	if bErr == nil || committed {
		t.Errorf("expected error on injected stage barrier, got committed=%v", committed)
	}
}

func TestStagingPostLinkBarrierFailure(t *testing.T) {
	s, testDir := setupStagingTest(t)

	inj := stagefixture.Inject(stagefixture.PostLink)
	_, cleanErr, dErr := s.stageAndCommit(testDir, "test3.json", []byte("data"), inj)
	if cleanErr != nil {
		t.Fatalf("unexpected cleanup error: %v", cleanErr)
	}
	if !errors.Is(dErr, prooferr.ErrUncertainDurability) {
		t.Errorf("expected ErrUncertainDurability, got: %v", dErr)
	}
	if _, statErr := os.Stat(filepath.Join(testDir, "test3.json")); statErr != nil {
		t.Errorf("destination must be preserved on uncertain durability: %v", statErr)
	}
}

func TestStagingCleanupFailure(t *testing.T) {
	s, testDir := setupStagingTest(t)

	inj := stagefixture.Inject(stagefixture.Cleanup)
	committed, cleanErr, sErr := s.stageAndCommit(testDir, "test4.json", []byte("data"), inj)
	if sErr != nil || !committed {
		t.Errorf("expected committed true on cleanup failure, got err=%v", sErr)
	}
	if cleanErr == nil {
		t.Errorf("expected cleanErr to be reported")
	}
	if _, statErr := os.Stat(filepath.Join(testDir, "test4.json")); statErr != nil {
		t.Errorf("destination must be committed: %v", statErr)
	}
}

type stageCreationCollision struct {
	faultfixture.BaseFaultInjector
	path string
	info os.FileInfo
}

func (h *stageCreationCollision) OnBeforeStageCreate(stage, _ string) error {
	h.path = stage
	f, err := os.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write([]byte("preexisting stage sentinel"))
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	h.info, err = os.Stat(stage)
	return err
}

func TestStageCreationCollisionPreservesExistingFile(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	hook := &stageCreationCollision{}
	committed, cleanup, err := s.stageAndCommit(td.Dir, "stage-collision.json", []byte("replacement"), hook)
	testassert.Must(t, cleanup)
	if committed || !errors.Is(err, os.ErrExist) {
		t.Fatalf("stage O_EXCL collision ignored: %v", err)
	}
	info, err := os.Stat(hook.path)
	testassert.Must(t, err)
	if !os.SameFile(info, hook.info) || string(testfiles.Read(t, hook.path)) != "preexisting stage sentinel" {
		t.Fatal("exclusive stage creation mutated existing file")
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "stage-collision.json"))
	for _, name := range []string{"submit.json", "provider.start", "outcome.json"} {
		testfiles.RequireAbsent(t, filepath.Join(td.Dir, name))
	}
	committed, cleanup, err = s.stageAndCommit(td.Dir, "stage-collision.json", []byte("fresh stage"), nil)
	testassert.Must(t, err)
	testassert.Must(t, cleanup)
	if !committed || string(testfiles.Read(t, filepath.Join(td.Dir, "stage-collision.json"))) != "fresh stage" {
		t.Fatal("fresh stage control did not commit")
	}
	info, err = os.Stat(hook.path)
	testassert.Must(t, err)
	if !os.SameFile(info, hook.info) || string(testfiles.Read(t, hook.path)) != "preexisting stage sentinel" {
		t.Fatal("control mutated collision")
	}
}

func TestOrderedPersistenceFaults(t *testing.T) {
	for _, fault := range []string{"write", "short-write", "file-barrier", "close", "link", "cleanup", "post-link", "after-barrier"} {
		t.Run(fault, func(t *testing.T) {
			testSubmissionFault(t, fault)
		})
	}
	t.Run("ordered-success", func(t *testing.T) {
		s := storefixture.Open(t, InitStore)
		td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
		_, meta, err := td.PreparedRecords()
		testassert.Must(t, err)
		hook := stagefixture.Track("", "")
		s.SetFaultInjector(hook)
		permit, err := td.PrepareSubmission(meta.SupervisorConfig)
		testassert.Must(t, err)
		testassert.Must(t, permit.Release())
		// The stage is unlinked before the single directory barrier, which
		// covers both names; success issues no separate cleanup barrier.
		expected := []string{"write", "file-barrier", "close", "link", "cleanup-destination", "cleanup", "post-link", "after-barrier"}
		if observed := eventKinds(hook.Events()); !reflect.DeepEqual(observed, expected) {
			t.Fatalf("bad order %v", hook.Events())
		}
	})
	t.Run("collision-unlink-failure-still-barriers", func(t *testing.T) {
		s := storefixture.Open(t, InitStore)
		td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
		committed, cleanup, err := s.stageAndCommit(td.Dir, "collision.json", []byte("winner"), nil)
		testassert.Must(t, err)
		testassert.Must(t, cleanup)
		if !committed {
			t.Fatal("missing winner")
		}
		// The loser's barrier repairs the winner's durability even when its
		// own stage removal fails; both outcomes are reported.
		hook := stagefixture.Track("", "cleanup-destination")
		committed, cleanup, err = s.stageAndCommit(td.Dir, "collision.json", []byte("loser"), hook)
		if committed || !errors.Is(err, os.ErrExist) || cleanup == nil {
			t.Fatalf("collision committed=%v cleanup=%v err=%v", committed, cleanup, err)
		}
		if kinds := eventKinds(hook.Events()); !slices.Contains(kinds, "cleanup-barrier") {
			t.Fatalf("failed loser unlink skipped the repairing barrier: %v", hook.Events())
		}
	})
	t.Run("collision-cleanup-barrier", func(t *testing.T) {
		s := storefixture.Open(t, InitStore)
		td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
		committed, cleanup, err := s.stageAndCommit(td.Dir, "collision.json", []byte("winner"), nil)
		testassert.Must(t, err)
		testassert.Must(t, cleanup)
		if !committed {
			t.Fatal("missing winner")
		}
		hook := stagefixture.Track("", "cleanup-barrier")
		committed, cleanup, err = s.stageAndCommit(td.Dir, "collision.json", []byte("loser"), hook)
		if committed || !errors.Is(err, os.ErrExist) {
			t.Fatalf("collision committed=%v err=%v", committed, err)
		}
		if cleanup == nil {
			t.Fatal("failed loser cleanup barrier was not reported")
		}
		if string(testfiles.Read(t, filepath.Join(td.Dir, "collision.json"))) != "winner" {
			t.Fatal("collision replaced winner bytes")
		}
	})
}

func eventKinds(events []string) []string {
	kinds := make([]string, 0, len(events))
	for _, event := range events {
		kinds = append(kinds, strings.SplitN(event, ":", 2)[0])
	}
	return kinds
}

func TestDestinationCollisionPreservesExistingBytes(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	name := "collision.json"
	committed, cleanup, err := s.stageAndCommit(td.Dir, name, []byte("old"), nil)
	testassert.Must(t, err)
	testassert.Must(t, cleanup)
	if !committed {
		t.Fatal("missing initial commit")
	}
	committed, cleanup, err = s.stageAndCommit(td.Dir, name, []byte("new"), nil)
	testassert.Must(t, cleanup)
	if committed || !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	if string(testfiles.Read(t, filepath.Join(td.Dir, name))) != "old" {
		t.Fatal("collision replaced bytes")
	}
}

func TestStagingRejectsFailureBesideEOF(t *testing.T) {
	s, dir := setupStagingTest(t)
	fault := errors.New("source validation failed")
	reader := io.MultiReader(strings.NewReader("prefix"), iotest.ErrReader(errors.Join(io.EOF, fault)))
	committed, cleanup, err := s.stageReader(dir, "result", reader, nil)
	if committed || cleanup != nil || !errors.Is(err, fault) {
		t.Errorf("incomplete stream: committed=%v cleanup=%v err=%v", committed, cleanup, err)
	}
	dest := filepath.Join(dir, "result")
	if _, statErr := os.Lstat(dest); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("unexpected publication: %v", statErr)
	}
	committed, cleanup, err = s.stageReader(dir, "result", strings.NewReader("complete"), nil)
	if !committed || cleanup != nil || err != nil {
		t.Fatalf("retry: committed=%v cleanup=%v err=%v", committed, cleanup, err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != "complete" {
		t.Fatalf("retry readback: %q, %v", got, err)
	}
}
