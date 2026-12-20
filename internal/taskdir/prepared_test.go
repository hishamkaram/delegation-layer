package taskdir

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/startrecord"
	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/submitfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

func TestOversizedPreparedControlNeverCommits(t *testing.T) {
	for _, record := range []string{"task", "meta"} {
		for name, text := range controlfixture.OversizedInputs() {
			t.Run(record+"/"+name, func(t *testing.T) {
				s := storefixture.Open(t, InitStore)
				req, meta, brief := taskfixture.Input(t, s.RootID)
				if record == "task" {
					req.RequestedConfig.Model = text
					meta.RequestedConfig = req.RequestedConfig
				} else {
					meta.ProviderVersion = text
				}
				td, err := s.CreateTask(req.TaskID, req, brief, meta)
				if td != nil {
					testassert.Must(t, td.Close())
				}
				if td != nil || !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
					t.Fatalf("oversized prepared control accepted: handle=%t err=%v", td != nil, err)
				}
				testfiles.RequireAbsent(t, filepath.Join(s.Root, "tasks", req.TaskID))
			})
		}
	}
}

func TestPreparedSizeCheckPreservesExistingMetadata(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	req, meta, brief := taskfixture.Input(t, s.RootID)
	reqData, err := controlrecord.MarshalCanonical(req)
	testassert.Must(t, err)
	meta.SpecSHA256 = taskdigest.ComputeSHA256(reqData)
	meta.CreatedAt = "2000-01-01T00:00:00Z"
	base, err := controlrecord.MarshalCanonical(meta)
	testassert.Must(t, err)
	meta.ProviderVersion = strings.Repeat("v", controlrecord.MaxControlRecordSize-len(base)+len(meta.ProviderVersion))
	td, err := s.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	defer storefixture.Close(t, td)
	permit, err := td.PrepareSubmission(meta.SupervisorConfig)
	testassert.Must(t, err)
	testassert.Must(t, permit.Release())
	path := filepath.Join(td.Dir, "meta.json")
	original := testfiles.Read(t, path)
	before, err := os.Stat(path)
	testassert.Must(t, err)
	if len(original) != controlrecord.MaxControlRecordSize {
		t.Fatalf("metadata fixture not at boundary: %d", len(original))
	}
	retryMeta := *meta
	retryMeta.CreatedAt = "2000-01-01T00:00:00.123456789Z"
	retry, err := s.CreateTask(req.TaskID, req, brief, &retryMeta)
	testassert.Must(t, err)
	defer storefixture.Close(t, retry)
	conflict := *meta
	conflict.ProviderVersion = "w" + meta.ProviderVersion[1:]
	rejected, err := s.CreateTask(req.TaskID, req, brief, &conflict)
	if rejected != nil {
		testassert.Must(t, rejected.Close())
	}
	if rejected != nil || !errors.Is(err, task.ErrRequestConflict) {
		t.Fatalf("changed version bypassed guarded metadata comparison: handle=%t err=%v", rejected != nil, err)
	}
	after, err := os.Stat(path)
	testassert.Must(t, err)
	if !os.SameFile(before, after) || !bytes.Equal(original, testfiles.Read(t, path)) {
		t.Fatal("retry replaced metadata")
	}
}

func briefTask(t *testing.T, brief []byte) *TaskDir {
	t.Helper()
	s := storefixture.Open(t, InitStore)
	req, meta, _ := taskfixture.Input(t, s.RootID)
	req.BriefLength = int64(len(brief))
	req.BriefSHA256 = taskdigest.ComputeSHA256(brief)
	td, err := s.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	return td
}

// preparedEntryErrors runs every prepared-set entry over the same current files.
func preparedEntryErrors(td *TaskDir) map[string]error {
	_, _, recordsErr := td.PreparedRecords()
	_, briefErr := td.ReadBrief()
	_, _, _, _, contextErr := td.loadAndValidatePreparedSetContext(context.Background())
	f, executionErr := td.OpenBriefForExecution()
	if executionErr == nil {
		executionErr = f.Close()
	}
	return map[string]error{"PreparedRecords": recordsErr, "ReadBrief": briefErr, "PreparedSetContext": contextErr, "OpenBriefForExecution": executionErr}
}

// requirePreparedEntries requires want (nil for success) from every entry and
// rejects a lower-precedence cause when reject is not nil.
func requirePreparedEntries(t *testing.T, td *TaskDir, want, reject error) {
	t.Helper()
	for name, err := range preparedEntryErrors(td) {
		if want == nil && err != nil || want != nil && !errors.Is(err, want) {
			t.Fatalf("%s error = %v, want %v", name, err, want)
		}
		if reject != nil && errors.Is(err, reject) {
			t.Fatalf("%s error = %v, must not report %v", name, err, reject)
		}
	}
}

func TestPreparedBriefIdentityUsesCurrentBytes(t *testing.T) {
	cases := []struct {
		name  string
		brief []byte
		want  error
	}{
		{"exact", []byte("hello brief"), nil},
		{"truncated", []byte("hello brie"), taskfault.ErrIdentityMismatch},
		{"same length changed", []byte("hello BRIEF"), taskfault.ErrIdentityMismatch},
		{"grown", []byte("hello brief!"), taskfault.ErrIdentityMismatch},
		{"oversized", make([]byte, task.MaxBriefSize+1), controlrecord.ErrControlRecordTooBig},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixtureStore := storefixture.Open(t, InitStore)
			td := taskfixture.Prepared(t, fixtureStore.RootID, fixtureStore.CreateTask)
			testfiles.Write(t, filepath.Join(td.Dir, "brief.md"), tc.brief)
			requirePreparedEntries(t, td, tc.want, nil)
		})
	}
}

func TestPreparedBriefAtMaximumSize(t *testing.T) {
	brief := bytes.Repeat([]byte("m"), task.MaxBriefSize)
	td := briefTask(t, brief)
	requirePreparedEntries(t, td, nil, nil)
	read, err := td.ReadBrief()
	testassert.Must(t, err)
	if !bytes.Equal(read, brief) {
		t.Fatal("ReadBrief changed a maximum-size brief")
	}
	f, err := td.OpenBriefForExecution()
	testassert.Must(t, err)
	offset, err := f.Seek(0, io.SeekCurrent)
	if err != nil || offset != 0 {
		storefixture.Close(t, f)
		t.Fatalf("execution descriptor offset = %d, %v; want rewound to 0", offset, err)
	}
	executed, err := io.ReadAll(f)
	testassert.Must(t, errors.Join(err, f.Close()))
	if !bytes.Equal(executed, brief) {
		t.Fatal("execution descriptor changed a maximum-size brief")
	}
	testfiles.Write(t, filepath.Join(td.Dir, "brief.md"), append(brief, 'm'))
	requirePreparedEntries(t, td, controlrecord.ErrControlRecordTooBig, nil)
}

func TestReadBriefReturnsCallerOwnedExactCopy(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, fixtureStore.RootID, fixtureStore.CreateTask)
	first, err := td.ReadBrief()
	testassert.Must(t, err)
	if !bytes.Equal(first, []byte("hello brief")) {
		t.Fatalf("ReadBrief = %q", first)
	}
	first[0] = 'X'
	second, err := td.ReadBrief()
	testassert.Must(t, err)
	if !bytes.Equal(second, []byte("hello brief")) || !bytes.Equal(testfiles.Read(t, filepath.Join(td.Dir, "brief.md")), []byte("hello brief")) {
		t.Fatalf("caller mutation reached the prepared brief: %q", second)
	}
}

func requireActingPreparedRefusal(t *testing.T, td *TaskDir, want error) {
	t.Helper()
	fault := prooffixture.FailRecords(td.Dir)
	td.store.SetFaultInjector(fault)
	t.Cleanup(func() { td.store.SetFaultInjector(nil) })
	if _, _, err := td.PreparedRecords(); !errors.Is(err, want) || fault.Proofs() != 0 {
		t.Fatalf("passive read = %v, proofs = %d", err, fault.Proofs())
	}
	req, meta, err := td.ProvePreparedRecords()
	if req != nil || meta != nil || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, want) {
		t.Errorf("acting on unproven records returned %v, %v, %v", req, meta, err)
	}
	reservation, err := td.ReserveSubmissionContext(t.Context(), supervisorref.SupervisorRef{})
	if reservation != nil || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, want) {
		t.Errorf("reserving with unproven records returned %v, %v", reservation, err)
	}
	td.store.SetFaultInjector(nil)
	if _, _, err = td.ProvePreparedRecords(); !errors.Is(err, want) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Errorf("proved malformed record = %v, want %v", err, want)
	}
}

func TestPreparedBriefFaultPrecedence(t *testing.T) {
	duplicate := []byte(`{"a":1,"a":2}`)
	cases := []struct {
		name         string
		brief        []byte
		record       string
		want, reject error
	}{
		{"brief read fault before request JSON", make([]byte, task.MaxBriefSize+1), "task.json", controlrecord.ErrControlRecordTooBig, controlrecord.ErrDuplicateKey},
		{"request JSON before brief identity", []byte("hello BRIEF"), "task.json", controlrecord.ErrDuplicateKey, taskfault.ErrIdentityMismatch},
		{"metadata JSON before brief identity", []byte("hello BRIEF"), "meta.json", controlrecord.ErrDuplicateKey, taskfault.ErrIdentityMismatch},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixtureStore := storefixture.Open(t, InitStore)
			td := taskfixture.Prepared(t, fixtureStore.RootID, fixtureStore.CreateTask)
			testfiles.Write(t, filepath.Join(td.Dir, "brief.md"), tc.brief)
			testfiles.Write(t, filepath.Join(td.Dir, tc.record), duplicate)
			requirePreparedEntries(t, td, tc.want, tc.reject)
			requireActingPreparedRefusal(t, td, tc.want)
		})
	}
}

func TestPreparedSetHashesRawControlBytes(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	_, _, spec, metaHash, err := td.loadAndValidatePreparedSet()
	testassert.Must(t, err)
	if spec != taskdigest.ComputeSHA256(testfiles.Read(t, filepath.Join(td.Dir, "task.json"))) || metaHash != taskdigest.ComputeSHA256(testfiles.Read(t, filepath.Join(td.Dir, "meta.json"))) {
		t.Fatal("prepared hashes are not the raw record digests")
	}
	for _, name := range []string{"task.json", "meta.json"} {
		path := filepath.Join(td.Dir, name)
		original := testfiles.Read(t, path)
		// Trailing whitespace decodes identically but changes the raw digest.
		testfiles.Write(t, path, append(append([]byte(nil), original...), '\n'))
		requirePreparedEntries(t, td, taskfault.ErrIdentityMismatch, nil)
		testfiles.Write(t, path, original)
		requirePreparedEntries(t, td, nil, nil)
	}
}

func TestPreparedGuardsValidateSubmitBeforeStart(t *testing.T) {
	badSchema := func(r *tasksubmit.SubmitRecord) { r.SchemaVersion++ }
	badSpec := func(r *tasksubmit.SubmitRecord) { r.SpecSHA256 = taskdigest.ComputeSHA256([]byte("other")) }
	cases := []struct {
		name         string
		brief        []byte
		submit       func(*tasksubmit.SubmitRecord)
		start        func(*startrecord.ProviderStartRecord)
		want, reject error
	}{
		{"submit identity before start schema", nil, badSpec, func(r *startrecord.ProviderStartRecord) { r.SchemaVersion++ }, taskfault.ErrIdentityMismatch, taskfault.ErrUnsupportedSchema},
		{"submit schema before start identity", nil, badSchema, func(r *startrecord.ProviderStartRecord) { r.BudgetNanos++ }, taskfault.ErrUnsupportedSchema, taskfault.ErrIdentityMismatch},
		{"start schema", nil, func(*tasksubmit.SubmitRecord) {}, func(r *startrecord.ProviderStartRecord) { r.SchemaVersion++ }, taskfault.ErrUnsupportedSchema, taskfault.ErrIdentityMismatch},
		{"brief before guards", make([]byte, task.MaxBriefSize+1), badSchema, nil, controlrecord.ErrControlRecordTooBig, taskfault.ErrUnsupportedSchema},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixtureStore := storefixture.Open(t, InitStore)
			td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
			submit := submitfixture.Submit[*SubmissionPermit](t, td)
			submitfixture.Receipt(t, td)
			runner := executionfixture.Consume(t, td.PrepareStart)
			start, err := runner.Record()
			testassert.Must(t, err)
			testassert.Must(t, runner.Release())
			mutateStartGuardForTest(t, td, start, tc.start)
			tc.submit(submit)
			data, err := controlrecord.MarshalCanonical(submit)
			testassert.Must(t, err)
			testfiles.Write(t, filepath.Join(td.Dir, "submit.json"), data)
			if tc.brief != nil {
				testfiles.Write(t, filepath.Join(td.Dir, "brief.md"), tc.brief)
			}
			requirePreparedEntries(t, td, tc.want, tc.reject)
			requireActingPreparedRefusal(t, td, tc.want)
		})
	}
}

// The bounded byte reader joins its close failure directly. A guard read
// reports the same failure under its control fact. Both may outlive the caller.
func TestPreparedRefusalRetainsIndependentReadFailures(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, fixtureStore.RootID, fixtureStore.CreateTask)
	fault := prooffixture.FailRecords(td.Dir)
	td.store.SetFaultInjector(fault)
	t.Cleanup(func() { td.store.SetFaultInjector(nil) })
	closeErr := &os.PathError{Op: "close", Path: "record", Err: io.ErrClosedPipe}
	guard := recordfault.Fact(td.store.Root, td.store.RootID, filepath.Join(td.Dir, "submit.json"), errors.Join(
		recordfault.Content(controlrecord.ErrControlRecordTooBig), recordfault.IO(closeErr)))
	for _, readErr := range []error{errors.Join(controlrecord.ErrControlRecordTooBig, closeErr), guard} {
		err := td.store.visibleRecordRefusal(td.Dir, errors.Join(readErr, context.Canceled))
		if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, controlrecord.ErrControlRecordTooBig) ||
			!errors.Is(err, closeErr) || !errors.Is(err, context.Canceled) {
			t.Errorf("prepared refusal lost independent faults or exposed unproven content: %v", err)
		}
	}
}

func TestPreparedGuardWithUnprovenContent(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	testfiles.Write(t, filepath.Join(td.Dir, "submit.json"), []byte(`{"a":1,"a":2}`))
	requireActingPreparedRefusal(t, td, controlrecord.ErrDuplicateKey)
}

func TestCreationRefusalProvesMalformedPreparedBytes(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{
		{"task.json", make([]byte, controlrecord.MaxControlRecordSize+1), controlrecord.ErrControlRecordTooBig},
		{"meta.json", []byte(`{"a":1,"a":2}`), controlrecord.ErrDuplicateKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := storefixture.Open(t, InitStore)
			req, meta, brief := taskfixture.Input(t, s.RootID)
			td, err := s.CreateTask(req.TaskID, req, brief, meta)
			testassert.Must(t, err)
			dir := td.Dir
			testassert.Must(t, td.Close())
			testfiles.Write(t, filepath.Join(dir, tc.name), tc.data)
			// Metadata is checked before creation. The other fragments are
			// checked after the lock directory's own barrier.
			pass := 0
			if tc.name != "meta.json" {
				pass = 1
			}
			s.SetFaultInjector(prooffixture.FailAfter(dir, pass))
			_, err = s.CreateTask(req.TaskID, req, brief, meta)
			s.SetFaultInjector(nil)
			if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, tc.want) || CreationNotAttempted(err) != (tc.name == "meta.json") {
				t.Errorf("creation on unproven records returned %v", err)
			}
			if _, err = s.CreateTask(req.TaskID, req, brief, meta); !errors.Is(err, tc.want) || errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("proved creation refusal = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestPreparedSetContextChecksBeforeAndAfterReads(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, fixtureStore.RootID, fixtureStore.CreateTask)
	request, meta, spec, metaHash, err := td.loadAndValidatePreparedSetContext(context.Background())
	testassert.Must(t, err)
	wantRequest, wantMeta, wantSpec, wantMetaHash, err := td.loadAndValidatePreparedSet()
	testassert.Must(t, err)
	if request.TaskID != wantRequest.TaskID || meta.TaskID != wantMeta.TaskID || spec != wantSpec || metaHash != wantMetaHash {
		t.Fatal("context prepared set differs from the plain prepared set")
	}
	// An oversized brief proves cancellation is observed before any read.
	testfiles.Write(t, filepath.Join(td.Dir, "brief.md"), make([]byte, task.MaxBriefSize+1))
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	var missing context.Context
	for name, ctx := range map[string]context.Context{"nil": missing, "canceled": canceled} {
		if _, _, _, _, err = td.loadAndValidatePreparedSetContext(ctx); !errors.Is(err, context.Canceled) || errors.Is(err, controlrecord.ErrControlRecordTooBig) {
			t.Fatalf("%s context prepared set error = %v, want only context.Canceled", name, err)
		}
		if _, _, err = td.store.readDigestContext(ctx, filepath.Join(td.Dir, "brief.md"), task.MaxBriefSize); !errors.Is(err, context.Canceled) || errors.Is(err, controlrecord.ErrControlRecordTooBig) {
			t.Fatalf("%s context digest error = %v, want only context.Canceled", name, err)
		}
	}
}

func TestPreparedSetRefusalsRequireProofOfVisibleRecords(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	req, meta, err := td.PreparedRecords()
	testassert.Must(t, err)
	brief, err := os.ReadFile(filepath.Join(td.Dir, "brief.md"))
	testassert.Must(t, err)
	submitfixture.Submit[*SubmissionPermit](t, td)
	// The visible brief no longer matches the request. Passive reports can
	// describe it, but acting consumers cannot refuse on it without proof.
	testassert.Must(t, os.WriteFile(filepath.Join(td.Dir, "brief.md"), []byte("different"), 0o600))
	fault := prooffixture.FailRecords(td.Dir)
	s.SetFaultInjector(fault)
	t.Cleanup(func() { s.SetFaultInjector(nil) })
	if _, _, readErr := td.PreparedRecords(); !errors.Is(readErr, taskfault.ErrIdentityMismatch) || fault.Proofs() != 0 {
		t.Fatalf("passive mismatch = %v, proofs = %d", readErr, fault.Proofs())
	}
	if _, _, proofErr := td.ProvePreparedRecords(); !errors.Is(proofErr, prooferr.ErrUncertainDurability) || errors.Is(proofErr, taskfault.ErrIdentityMismatch) {
		t.Errorf("acting mismatch = %v", proofErr)
	}
	if _, err = td.ReserveSubmissionContext(t.Context(), meta.SupervisorConfig); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Errorf("reservation over inconsistent records = %v", err)
	}
	s.SetFaultInjector(nil)
	if _, _, err = td.ProvePreparedRecords(); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("proven mismatch = %v", err)
	}
	testassert.Must(t, os.Remove(filepath.Join(td.Dir, "brief.md")))
	s.SetFaultInjector(prooffixture.FailAfter(td.Dir, 1))
	_, err = s.CreateTask(req.TaskID, req, brief, meta)
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrInvariantFault) {
		t.Errorf("unproven submission guard = %v", err)
	}
	if _, err = s.CreateTask(req.TaskID, req, brief, meta); !errors.Is(err, task.ErrInvariantFault) {
		t.Fatalf("proven submission guard = %v", err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "brief.md"))
}
