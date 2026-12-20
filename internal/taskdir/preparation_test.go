package taskdir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/stagename"
)

var preparedRecordNames = []string{"brief.md", "task.json", "meta.json"}

// preparedBatchFault fails one publication step of one prepared record and
// records the order of every batch step.
type preparedBatchFault struct {
	faultfixture.BaseFaultInjector
	step, record string
	events       []string
}

var errPreparedBatchFault = errors.New("injected prepared batch fault")

func (f *preparedBatchFault) hit(step, path string) error {
	name := filepath.Base(path)
	f.events = append(f.events, step+":"+name)
	if step == f.step && name == f.record {
		return errPreparedBatchFault
	}
	return nil
}

func (f *preparedBatchFault) OnStageWrite(dest string, data []byte) (int, error) {
	return len(data), f.hit("write", dest)
}
func (f *preparedBatchFault) OnStageBarrier(dest string) error { return f.hit("barrier", dest) }
func (f *preparedBatchFault) OnStageClose(dest string) error   { return f.hit("close", dest) }
func (f *preparedBatchFault) OnLink(_, dest string) error      { return f.hit("link", dest) }
func (f *preparedBatchFault) OnPostLinkDirBarrier(dest string) error {
	return f.hit("post-link", dest)
}

func (f *preparedBatchFault) OnAfterLinkDirBarrier(dest string) error {
	return f.hit("after-barrier", dest)
}

func (f *preparedBatchFault) OnCleanupDestination(dest, _ string) error {
	return f.hit("unlink", dest)
}

func (f *preparedBatchFault) OnCleanupDirBarrier(dir string) error {
	return f.hit("cleanup-barrier", dir)
}

// A failure before anything is linked still barriers the removal of every
// stage it created, including a first stage removed after its failed write.
func TestPreparedBatchFailureBeforeAnyLinkStillBarriersCleanup(t *testing.T) {
	for _, step := range []string{"write", "barrier", "close", "link"} {
		t.Run(step, func(t *testing.T) {
			fixture := storefixture.NewOwner(t, InitStore)
			req, meta, brief := taskfixture.Input(t, fixture.Primary().RootID)
			hook := &preparedBatchFault{step: step, record: preparedRecordNames[0]}
			fixture.Primary().SetFaultInjector(hook)
			td, err := fixture.Primary().CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
			ownContextTask(t, fixture, td)
			if !errors.Is(err, errPreparedBatchFault) {
				t.Fatalf("injected %s fault was ignored: %v", step, err)
			}
			if !slices.ContainsFunc(hook.events, func(event string) bool { return strings.HasPrefix(event, "cleanup-barrier:") }) {
				t.Fatalf("stage removal after a %s fault was not barriered: %v", step, hook.events)
			}
		})
	}
}

// The prepared records are written and barriered before any is linked, and
// every link precedes the single directory barrier that covers the batch.
func TestPreparedRecordsShareOneBatchBarrier(t *testing.T) {
	fixture := storefixture.NewOwner(t, InitStore)
	req, meta, brief := taskfixture.Input(t, fixture.Primary().RootID)
	hook := &preparedBatchFault{}
	fixture.Primary().SetFaultInjector(hook)
	td, err := fixture.Primary().CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
	ownContextTask(t, fixture, td)
	testassert.Must(t, err)
	lastBarrier, firstLink := -1, len(hook.events)
	lastLink, firstPostLink := -1, len(hook.events)
	for index, event := range hook.events {
		switch step, _, _ := strings.Cut(event, ":"); step {
		case "barrier":
			lastBarrier = index
		case "link":
			firstLink = min(firstLink, index)
			lastLink = index
		case "post-link":
			firstPostLink = min(firstPostLink, index)
		}
	}
	if lastBarrier < 0 || lastBarrier >= firstLink || lastLink >= firstPostLink {
		t.Fatalf("batch steps out of order: %v", hook.events)
	}
	for _, name := range preparedRecordNames {
		for _, step := range []string{"write", "barrier", "close", "link", "unlink", "post-link", "after-barrier"} {
			if !slices.Contains(hook.events, step+":"+name) {
				t.Fatalf("missing %s for %s: %v", step, name, hook.events)
			}
		}
	}
	assertNoStageResidue(t, td.Dir)
}

// A failure at any step of record k still publishes the accepted prefix,
// leaves no stage of this call behind, and retry completes the same request.
func TestPreparedBatchFailureKeepsRecoverablePrefix(t *testing.T) {
	for _, step := range []string{"write", "barrier", "close", "link"} {
		for index, record := range preparedRecordNames {
			t.Run(fmt.Sprintf("%s-%s", step, record), func(t *testing.T) {
				fixture := storefixture.NewOwner(t, InitStore)
				req, meta, brief := taskfixture.Input(t, fixture.Primary().RootID)
				fixture.Primary().SetFaultInjector(&preparedBatchFault{step: step, record: record})
				td, err := fixture.Primary().CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
				ownContextTask(t, fixture, td)
				if !errors.Is(err, errPreparedBatchFault) {
					t.Fatalf("injected %s fault was ignored: %v", step, err)
				}
				dir := filepath.Join(fixture.Primary().Root, "tasks", req.TaskID)
				assertPreparedPrefix(t, dir, index)
				assertNoStageResidue(t, dir)
				assertPreparedRetryCompletes(t, fixture, req, meta, brief)
			})
		}
	}
}

// assertPreparedPrefix requires exactly the records before position failed.
func assertPreparedPrefix(t *testing.T, dir string, failed int) {
	t.Helper()
	for position, name := range preparedRecordNames {
		if position >= failed {
			testfiles.RequireAbsent(t, filepath.Join(dir, name))
			continue
		}
		if _, statErr := os.Lstat(filepath.Join(dir, name)); statErr != nil {
			t.Fatalf("accepted prefix record %s lost: %v", name, statErr)
		}
	}
}

// A fault after the links, before the shared barrier, leaves every linked
// record uncertain rather than reported as published; retry classifies the
// durable records as matching and completes.
func TestPreparedBatchBarrierFaultIsUncertain(t *testing.T) {
	fixture := storefixture.NewOwner(t, InitStore)
	req, meta, brief := taskfixture.Input(t, fixture.Primary().RootID)
	fixture.Primary().SetFaultInjector(&preparedBatchFault{step: "post-link", record: "meta.json"})
	td, err := fixture.Primary().CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
	ownContextTask(t, fixture, td)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, errPreparedBatchFault) {
		t.Fatalf("failed shared barrier was not uncertain: %v", err)
	}
	dir := filepath.Join(fixture.Primary().Root, "tasks", req.TaskID)
	for _, name := range preparedRecordNames {
		if _, statErr := os.Lstat(filepath.Join(dir, name)); statErr != nil {
			t.Fatalf("linked record %s missing: %v", name, statErr)
		}
	}
	assertNoStageResidue(t, dir)
	assertPreparedRetryCompletes(t, fixture, req, meta, brief)
}

// A failed stage removal is reported after the shared barrier still runs; the
// records are published and the retained stage is ordinary scavenger residue.
func TestPreparedBatchUnlinkFaultStillBarriers(t *testing.T) {
	fixture := storefixture.NewOwner(t, InitStore)
	req, meta, brief := taskfixture.Input(t, fixture.Primary().RootID)
	hook := &preparedBatchFault{step: "unlink", record: "task.json"}
	fixture.Primary().SetFaultInjector(hook)
	td, err := fixture.Primary().CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
	ownContextTask(t, fixture, td)
	if !errors.Is(err, errPreparedBatchFault) {
		t.Fatalf("failed stage removal was not reported: %v", err)
	}
	if !slices.Contains(hook.events, "after-barrier:meta.json") {
		t.Fatalf("shared barrier skipped after unlink failure: %v", hook.events)
	}
	assertPreparedRetryCompletes(t, fixture, req, meta, brief)
}

func assertNoStageResidue(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	testassert.Must(t, err)
	for _, entry := range entries {
		if stagename.Recognized(entry.Name()) {
			t.Fatalf("stage residue %s left in %s", entry.Name(), dir)
		}
	}
}

func assertPreparedRetryCompletes(t *testing.T, fixture *storefixture.Owner[*Store], req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, brief []byte) {
	t.Helper()
	fixture.Primary().SetFaultInjector(nil)
	retried, err := fixture.Primary().CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
	ownContextTask(t, fixture, retried)
	testassert.Must(t, err)
	actual, _, err := retried.PreparedRecords()
	testassert.Must(t, err)
	if actual.TaskID != req.TaskID || actual.BriefSHA256 != req.BriefSHA256 {
		t.Fatal("retry replaced the accepted request")
	}
}
