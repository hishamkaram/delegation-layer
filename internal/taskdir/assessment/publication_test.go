package assessment_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskrecheck "github.com/hishamkaram/delegation-layer/internal/task/recheck"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/assessment"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/predicatefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

type recheckInterpreterFixture struct {
	ref         predicateref.PredicateRef
	target      predicateref.PredicateRef
	verdict     string
	answer      string
	diagnostics []outputdiagnostic.OutputDiagnostic
	calls       atomic.Int32
	heldReader  io.Reader
	heldWriter  io.Writer
}

func (f *recheckInterpreterFixture) Reference() predicateref.PredicateRef { return f.ref }
func (f *recheckInterpreterFixture) Target() predicateref.PredicateRef    { return f.target }
func (f *recheckInterpreterFixture) CanRecover(source predicateref.PredicateRef) bool {
	return source.Adapter == "fixture:test"
}

func (f *recheckInterpreterFixture) Evaluate(predicate.Input, predicate.Evidence, io.Writer) (taskinterpretation.Interpretation, error) {
	return taskinterpretation.Interpretation{Verdict: task.VerdictRejected, Refusal: "source refusal", Diagnostics: outputdiagnostic.CloneOutputDiagnostics(f.diagnostics)}, nil
}

func (f *recheckInterpreterFixture) Recover(input predicate.Input, evidence predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	f.calls.Add(1)
	if !input.Seal.Predicate.Equal(f.target) && input.Seal.Predicate.Adapter != "fixture:test" {
		return taskinterpretation.Interpretation{}, taskfault.ErrIdentityMismatch
	}
	var retained io.Reader
	if err := evidence.Read(predicate.Stdout, func(reader io.Reader) error {
		retained = reader
		_, err := io.Copy(io.Discard, reader)
		return err
	}); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	f.heldReader = retained
	f.heldWriter = out
	if f.verdict == task.VerdictRejected {
		return taskinterpretation.Interpretation{Verdict: task.VerdictRejected, Refusal: "still rejected", Diagnostics: outputdiagnostic.CloneOutputDiagnostics(f.diagnostics)}, nil
	}
	if _, err := io.WriteString(out, f.answer); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	return taskinterpretation.Interpretation{Verdict: task.VerdictCommitted, Diagnostics: outputdiagnostic.CloneOutputDiagnostics(f.diagnostics)}, nil
}

func rejectedTaskForRecheck(t *testing.T, recovery *recheckInterpreterFixture) (*taskdir.Store, *taskdir.TaskDir, predicateref.PredicateRef) {
	t.Helper()
	source := predicatefixture.Source()
	sourceInterpreter := &recheckInterpreterFixture{ref: source, target: source, verdict: task.VerdictRejected, diagnostics: []outputdiagnostic.OutputDiagnostic{{Code: "invalid_output", Message: "source output was not accepted", Field: "result"}}}
	registry, err := predicate.New(sourceInterpreter, recovery)
	testassert.Must(t, err)
	store, err := taskdir.InitStoreWithPredicates(filepath.Join(t.TempDir(), "state"), registry)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, store.Close()) })
	req, meta, brief := taskfixture.Input(t, store.RootID)
	meta.Predicate = source
	td, err := store.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	permit := executionfixture.Consume(t, td.PrepareStart)
	testassert.Must(t, td.RecordStarted(1))
	testassert.Must(t, td.WriteRawFiles("source raw", "source stderr"))
	_, err = td.Seal(exitrecord.InvocationStarted, 0, "", source)
	testassert.Must(t, err)
	testassert.Must(t, permit.Release())
	outcome, cleanup, collectErr := td.Collect(source)
	testassert.Must(t, cleanup)
	testassert.Must(t, collectErr)
	if outcome == nil || outcome.Verdict != task.VerdictRejected {
		t.Fatalf("source outcome=%+v", outcome)
	}
	if len(outcome.Diagnostics) != 1 || outcome.Diagnostics[0].Code != "invalid_output" {
		t.Fatalf("source diagnostic was not published: %+v", outcome)
	}
	return store, td, source
}

func TestRecheckRecoversWithoutMutatingOriginalEvidenceAndCaches(t *testing.T) {
	target := predicatefixture.Recovery("codex:exec", "recovery-v1")
	recovery := &recheckInterpreterFixture{ref: target, target: target, verdict: task.VerdictCommitted, answer: "recovered answer"}
	_, td, source := rejectedTaskForRecheck(t, recovery)
	originalOutcome := testfiles.Read(t, filepath.Join(td.Dir, "outcome.json"))
	originalSeal := testfiles.Read(t, filepath.Join(td.Dir, "provider.exit"))
	originalRaw := testfiles.Read(t, filepath.Join(td.Dir, "raw", "stdout"))

	result, err := td.Recheck(recovery)
	testassert.Must(t, err)
	if result.Report.Status != taskrecheck.RecheckStatusRecovered || result.Report.TargetPredicate != target || result.AnswerPath == "" {
		t.Fatalf("unexpected recheck result: %+v", result)
	}
	if result.Report.SourcePredicate != source || result.Report.Result == nil {
		t.Fatalf("source/result descriptors missing: %+v", result.Report)
	}
	if string(testfiles.Read(t, filepath.Join(td.Dir, result.AnswerPath))) != "recovered answer" {
		t.Fatal("recovered answer was not durable")
	}
	if !bytes.Equal(originalOutcome, testfiles.Read(t, filepath.Join(td.Dir, "outcome.json"))) ||
		!bytes.Equal(originalSeal, testfiles.Read(t, filepath.Join(td.Dir, "provider.exit"))) ||
		!bytes.Equal(originalRaw, testfiles.Read(t, filepath.Join(td.Dir, "raw", "stdout"))) {
		t.Fatal("recheck mutated original evidence")
	}
	if recovery.calls.Load() != 1 {
		t.Fatalf("initial recovery calls=%d", recovery.calls.Load())
	}
	second, err := td.Recheck(recovery)
	testassert.Must(t, err)
	if second.AssessmentID != result.AssessmentID || recovery.calls.Load() != 1 {
		t.Fatalf("cached recovery was re-evaluated: first=%+v second=%+v calls=%d", result, second, recovery.calls.Load())
	}
	if _, cleanupErr, collectErr := td.Collect(source); cleanupErr != nil || collectErr != nil {
		err = errors.Join(cleanupErr, collectErr)
		t.Fatalf("original rejection became unreadable: %v", err)
	}
	assertRecoveryCapabilitiesExpired(t, recovery)
}

func assertRecoveryCapabilitiesExpired(t *testing.T, recovery *recheckInterpreterFixture) {
	t.Helper()
	if recovery.heldReader == nil || recovery.heldWriter == nil {
		t.Fatal("recovery capabilities were not retained for lifetime test")
	}
	if _, err := recovery.heldReader.Read(make([]byte, 1)); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("retained evidence reader remained usable: %v", err)
	}
	if _, err := recovery.heldWriter.Write([]byte("late")); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("retained recovery writer remained usable: %v", err)
	}
}

func TestRecheckRetriesAfterPayloadAndReportDurabilityUncertainty(t *testing.T) {
	for _, target := range []string{assessment.AnswerName, assessment.ReportName} {
		t.Run(target, func(t *testing.T) {
			ref := predicatefixture.Recovery("codex:exec", "fault-retry-v1")
			recovery := &recheckInterpreterFixture{ref: ref, target: ref, verdict: task.VerdictCommitted, answer: "retry answer"}
			store, td, _ := rejectedTaskForRecheck(t, recovery)
			store.SetFaultInjector(stagefixture.Track(target, "post-link"))
			if _, err := td.Recheck(recovery); !errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("first recheck error=%v", err)
			}
			store.SetFaultInjector(nil)
			result, err := td.Recheck(recovery)
			testassert.Must(t, err)
			if result.Report.Status != taskrecheck.RecheckStatusRecovered || result.AnswerPath == "" {
				t.Fatalf("retry did not recover: %+v", result)
			}
			wantCalls := int32(1)
			if target == assessment.AnswerName {
				wantCalls = 2
			}
			if got := recovery.calls.Load(); got != wantCalls {
				t.Fatalf("recovery calls=%d, want %d", got, wantCalls)
			}
		})
	}
}

func TestConcurrentEqualRechecksConvergeToOneReport(t *testing.T) {
	ref := predicatefixture.Recovery("codex:exec", "concurrent-v1")
	recovery := &recheckInterpreterFixture{ref: ref, target: ref, verdict: task.VerdictCommitted, answer: "concurrent answer"}
	store, td, _ := rejectedTaskForRecheck(t, recovery)
	other, err := store.OpenTask(td.TaskID)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, other.Close()) })

	start := make(chan struct{})
	results := make(chan struct {
		result *assessment.Result
		err    error
	}, 2)
	var group sync.WaitGroup
	for _, handle := range []*taskdir.TaskDir{td, other} {
		group.Add(1)
		go func(handle *taskdir.TaskDir) {
			defer group.Done()
			<-start
			result, err := handle.Recheck(recovery)
			results <- struct {
				result *assessment.Result
				err    error
			}{result, err}
		}(handle)
	}
	close(start)
	group.Wait()
	close(results)
	var assessmentID string
	for result := range results {
		testassert.Must(t, result.err)
		if result.result == nil || result.result.Report == nil {
			t.Fatal("concurrent recheck returned no report")
		}
		if assessmentID == "" {
			assessmentID = result.result.AssessmentID
		} else if result.result.AssessmentID != assessmentID {
			t.Fatalf("concurrent assessments diverged: %s and %s", assessmentID, result.result.AssessmentID)
		}
	}
	if got := recovery.calls.Load(); got != 1 {
		t.Fatalf("concurrent requests evaluated recovery %d times", got)
	}
}

func TestRejectedRecheckStoresDiagnosticWithoutAnswer(t *testing.T) {
	target := predicatefixture.Recovery("claude:print", "recovery-refusal-v1")
	diagnostic := outputdiagnostic.OutputDiagnostic{Code: "incomplete_output", Message: "required terminal record was not observed", Field: "terminal"}
	recovery := &recheckInterpreterFixture{ref: target, target: target, verdict: task.VerdictRejected, diagnostics: []outputdiagnostic.OutputDiagnostic{diagnostic}}
	_, td, _ := rejectedTaskForRecheck(t, recovery)
	result, err := td.Recheck(recovery)
	testassert.Must(t, err)
	if result.Report.Status != taskrecheck.RecheckStatusRejected || result.Report.Result != nil || result.AnswerPath != "" {
		t.Fatalf("rejected recheck retained an answer: %+v", result)
	}
	if len(result.Report.Diagnostics) != 1 || result.Report.Diagnostics[0] != diagnostic {
		t.Fatalf("diagnostic was not retained: %+v", result.Report.Diagnostics)
	}
	if _, err = os.Lstat(filepath.Join(td.Dir, "rechecks", result.AssessmentID, assessment.AnswerName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected recheck created result: %v", err)
	}
}

func requireRefusalPath(t *testing.T, store *taskdir.Store, dirs []string, want error, read func() error) {
	t.Helper()
	proof := &prooffixture.DirectoryTrace{}
	store.SetFaultInjector(proof)
	defer store.SetFaultInjector(nil)
	proof.RequireRefusal(t, dirs, want, read)
}

// An offer reports the same fault without proving it. A recheck proves
// the original task first, then any cached report in its own directory.
func checkRecheckRefusal(t *testing.T, store *taskdir.Store, td *taskdir.TaskDir, recovery *recheckInterpreterFixture, want error, dirs ...string) {
	t.Helper()
	probe := &prooffixture.DirectoryTrace{Fail: syscall.EIO}
	store.SetFaultInjector(probe)
	available, err := td.RecheckAvailable(recovery)
	store.SetFaultInjector(nil)
	if available || !errors.Is(err, want) || len(probe.Dirs) != 0 {
		t.Errorf("recheck offer = %v, %v with proofs %v, want %v with no proof", available, err, probe.Dirs, want)
	}
	requireRefusalPath(t, store, dirs, want, func() error {
		result, recheckErr := td.Recheck(recovery)
		if result != nil || errors.Is(recheckErr, prooferr.ErrUncertainDurability) && errors.Is(recheckErr, task.ErrEvidenceFault) {
			t.Errorf("unproven recheck result = %+v, %v", result, recheckErr)
		}
		return recheckErr
	})
}

func TestRecheckProvesCommittedOutcome(t *testing.T) {
	fixtureStore := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, fixtureStore.RootID, fixtureStore.CreateTask)
	executionfixture.Seal(t, td)
	if outcome := executionfixture.Collect(t, td.Collect); outcome.Verdict != task.VerdictCommitted {
		t.Fatalf("source outcome = %+v", outcome)
	}
	ref := predicatefixture.Recovery("codex:exec", "committed-v1")
	recovery := &recheckInterpreterFixture{ref: ref, target: ref}
	checkRecheckRefusal(t, fixtureStore, td, recovery, taskrecheck.ErrRecheckNotRejected, td.Dir)
	if recovery.calls.Load() != 0 {
		t.Fatal("recovery ran on a committed outcome")
	}
}

func TestRecheckProvesSourceDependentInterpreterRefusal(t *testing.T) {
	ref := predicatefixture.Recovery("codex:exec", "target-v1")
	store, td, source := rejectedTaskForRecheck(t, &recheckInterpreterFixture{ref: ref, target: ref})
	// A mismatched interpreter registration fails independently, but an
	// otherwise valid target rejected for matching this source depends on it.
	invalid := &recheckInterpreterFixture{ref: source, target: ref}
	checkRecheckWithoutFurtherProof(t, store, td, invalid, predicate.ErrRecoveryUnsupported)
	same := &recheckInterpreterFixture{ref: source, target: source}
	checkRecheckRefusal(t, store, td, same, predicate.ErrRecoveryUnsupported, td.Dir)
}

func checkRecheckWithoutFurtherProof(t *testing.T, store *taskdir.Store, td *taskdir.TaskDir, recovery *recheckInterpreterFixture, want error, dirs ...string) {
	t.Helper()
	probe := &prooffixture.DirectoryTrace{Fail: syscall.EIO, Pass: len(dirs)}
	store.SetFaultInjector(probe)
	defer store.SetFaultInjector(nil)
	result, err := td.Recheck(recovery)
	if result != nil || !errors.Is(err, want) || errors.Is(err, prooferr.ErrUncertainDurability) || !slices.Equal(probe.Dirs, dirs) {
		t.Errorf("recheck refusal = %+v, %v with proofs %v, want %v with proofs %v", result, err, probe.Dirs, want, dirs)
	}
}

func TestRecheckSkipsProofOnUnavailableSeal(t *testing.T) {
	target := predicatefixture.Recovery("codex:exec", "unavailable-seal-v1")
	recovery := &recheckInterpreterFixture{ref: target, target: target}
	store, td, _ := rejectedTaskForRecheck(t, recovery)
	path := filepath.Join(td.Dir, "provider.exit")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	probe := &prooffixture.DirectoryTrace{Fail: syscall.EIO}
	store.SetFaultInjector(probe)
	available, err := td.RecheckAvailableContext(ctx, recovery)
	store.SetFaultInjector(nil)
	if available || !errors.Is(err, context.Canceled) || len(probe.Dirs) != 0 {
		t.Errorf("canceled offer = %v, %v with proofs %v", available, err, probe.Dirs)
	}
	testassert.Must(t, os.Chmod(path, 0))
	checkRecheckWithoutFurtherProof(t, store, td, recovery, syscall.EACCES)
	testassert.Must(t, os.Chmod(path, 0o600))
	testassert.Must(t, os.Rename(path, path+".original"))
	checkRecheckWithoutFurtherProof(t, store, td, recovery, task.ErrNoSeal)
	testassert.Must(t, os.Symlink(path+".original", path))
	checkRecheckWithoutFurtherProof(t, store, td, recovery, syscall.ELOOP)
}

func TestRecheckProvesRawSymlink(t *testing.T) {
	target := predicatefixture.Recovery("codex:exec", "unavailable-raw-v1")
	recovery := &recheckInterpreterFixture{ref: target, target: target}
	store, td, _ := rejectedTaskForRecheck(t, recovery)
	path := filepath.Join(td.Dir, "raw", "stdout")
	testassert.Must(t, os.Rename(path, path+".original"))
	testassert.Must(t, os.Symlink(path+".original", path))
	checkRecheckRefusal(t, store, td, recovery, syscall.ELOOP, td.Dir)
}

func TestRecheckProvesUnsupportedSealRevision(t *testing.T) {
	target := predicatefixture.Recovery("codex:exec", "unsupported-seal-v1")
	recovery := &recheckInterpreterFixture{ref: target, target: target}
	store, td, _ := rejectedTaskForRecheck(t, recovery)
	path := filepath.Join(td.Dir, "provider.exit")
	var seal exitrecord.ProviderExitRecord
	testassert.Must(t, controlrecord.DecodeStrict(testfiles.Read(t, path), &seal))
	seal.SchemaVersion++
	data, err := controlrecord.MarshalCanonical(&seal)
	testassert.Must(t, err)
	testfiles.Write(t, path, data)
	checkRecheckRefusal(t, store, td, recovery, taskfault.ErrUnsupportedSchema, td.Dir)
}

func TestRecheckRejectsCorruptCachedAnswer(t *testing.T) {
	target := predicatefixture.Recovery("codex:exec", "corrupt-cache-v1")
	recovery := &recheckInterpreterFixture{ref: target, target: target, verdict: task.VerdictCommitted, answer: "stable"}
	store, td, _ := rejectedTaskForRecheck(t, recovery)
	result, err := td.Recheck(recovery)
	testassert.Must(t, err)
	path := filepath.Join(td.Dir, result.AnswerPath)
	testassert.Must(t, os.Chmod(path, 0))
	checkRecheckWithoutFurtherProof(t, store, td, recovery, syscall.EACCES, td.Dir)
	testassert.Must(t, os.Chmod(path, 0o600))
	testfiles.Write(t, path, []byte("tampered"))
	checkRecheckRefusal(t, store, td, recovery, task.ErrEvidenceFault, td.Dir, filepath.Dir(path))
	testassert.Must(t, os.Rename(path, path+".original"))
	testassert.Must(t, os.Symlink(path+".original", path))
	checkRecheckRefusal(t, store, td, recovery, syscall.ELOOP, td.Dir, filepath.Dir(path))
	if recovery.calls.Load() != 1 {
		t.Fatalf("corrupt cache triggered a new recovery call: %d", recovery.calls.Load())
	}
}

func TestRecheckRejectsCorruptSourceEvidence(t *testing.T) {
	for _, test := range []struct {
		name   string
		path   string
		data   []byte
		wantIn error
	}{
		{name: "brief", path: "brief.md", data: []byte("tampered"), wantIn: taskfault.ErrIdentityMismatch},
		{name: "seal", path: "provider.exit", data: []byte("not-json"), wantIn: task.ErrEvidenceFault},
		{name: "raw", path: filepath.Join("raw", "stdout"), data: []byte("changed"), wantIn: task.ErrEvidenceFault},
		{name: "payload", path: "publish.reject", data: []byte("changed"), wantIn: task.ErrEvidenceFault},
		{name: "outcome", path: "outcome.json", data: []byte("not-json"), wantIn: task.ErrInvariantFault},
	} {
		t.Run(test.name, func(t *testing.T) {
			target := predicatefixture.Recovery("codex:exec", "corrupt-source-"+test.name)
			recovery := &recheckInterpreterFixture{ref: target, target: target, verdict: task.VerdictCommitted, answer: "must not run"}
			store, td, _ := rejectedTaskForRecheck(t, recovery)
			testfiles.Write(t, filepath.Join(td.Dir, test.path), test.data)
			checkRecheckRefusal(t, store, td, recovery, test.wantIn, td.Dir)
			if recovery.calls.Load() != 0 {
				t.Fatalf("corrupt %s invoked recovery", test.name)
			}
		})
	}
}

func TestRecheckProvesMalformedCachedReportButNotARefusedOpen(t *testing.T) {
	target := predicatefixture.Recovery("codex:exec", "malformed-report-v1")
	recovery := &recheckInterpreterFixture{ref: target, target: target, verdict: task.VerdictCommitted, answer: "stable"}
	store, td, _ := rejectedTaskForRecheck(t, recovery)
	result, err := td.Recheck(recovery)
	testassert.Must(t, err)
	path := filepath.Join(td.Dir, result.ReportPath)
	testfiles.Write(t, path, []byte("not-json"))
	checkRecheckRefusal(t, store, td, recovery, task.ErrEvidenceFault, td.Dir, filepath.Dir(path))
	testassert.Must(t, os.Rename(path, path+".original"))
	testassert.Must(t, os.Symlink(path+".original", path))
	checkRecheckWithoutFurtherProof(t, store, td, recovery, syscall.ELOOP, td.Dir)
	if recovery.calls.Load() != 1 {
		t.Fatal("unreadable report triggered a new recovery")
	}
}

func TestRecheckRejectsUnsupportedCachedReportRevision(t *testing.T) {
	target := predicatefixture.Recovery("codex:exec", "unsupported-report-v1")
	recovery := &recheckInterpreterFixture{ref: target, target: target, verdict: task.VerdictCommitted, answer: "stable"}
	store, td, _ := rejectedTaskForRecheck(t, recovery)
	result, err := td.Recheck(recovery)
	testassert.Must(t, err)
	path := filepath.Join(td.Dir, result.ReportPath)
	reportData := testfiles.Read(t, path)
	var report taskrecheck.RecheckReport
	testassert.Must(t, controlrecord.DecodeStrict(reportData, &report))
	report.SchemaVersion++
	reportData, err = controlrecord.MarshalCanonical(&report)
	testassert.Must(t, err)
	testfiles.Write(t, path, reportData)
	checkRecheckRefusal(t, store, td, recovery, taskfault.ErrUnsupportedSchema, td.Dir, filepath.Dir(path))
	if recovery.calls.Load() != 1 {
		t.Fatalf("unsupported cached revision invoked recovery: %d", recovery.calls.Load())
	}
}

func TestCachedRecheckRevalidatesOriginalRawEvidence(t *testing.T) {
	for _, path := range []string{"raw/stdout", "raw/stderr"} {
		t.Run(path, func(t *testing.T) {
			target := predicatefixture.Recovery("codex:exec", "cached-source-v1")
			recovery := &recheckInterpreterFixture{ref: target, target: target, verdict: task.VerdictCommitted, answer: "stable"}
			_, td, _ := rejectedTaskForRecheck(t, recovery)
			_, err := td.Recheck(recovery)
			testassert.Must(t, err)
			testfiles.Write(t, filepath.Join(td.Dir, path), []byte("changed source"))
			if _, err = td.Recheck(recovery); !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("cached recovery accepted corrupt source: %v", err)
			}
			if available, availableErr := td.RecheckAvailable(recovery); available || !errors.Is(availableErr, task.ErrEvidenceFault) {
				t.Fatalf("corrupt recovery availability: %v %v", available, availableErr)
			}
			if recovery.calls.Load() != 1 {
				t.Fatal("corrupt source was reinterpreted")
			}
		})
	}
}

func TestCachedRecheckRepeatsReportDurabilityBarrier(t *testing.T) {
	ref := predicatefixture.Recovery("codex:exec", "cached-barrier-v1")
	recovery := &recheckInterpreterFixture{ref: ref, target: ref, verdict: task.VerdictCommitted, answer: "answer"}
	store, td, _ := rejectedTaskForRecheck(t, recovery)
	store.SetFaultInjector(stagefixture.Track(assessment.ReportName, "post-link"))
	for attempt := range 2 {
		if _, err := td.Recheck(recovery); !errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("attempt %d skipped report durability barrier: %v", attempt, err)
		}
	}
	store.SetFaultInjector(nil)
	_, err := td.Recheck(recovery)
	testassert.Must(t, err)
	if recovery.calls.Load() != 1 {
		t.Fatal("visible report was reinterpreted")
	}
}

func TestRecheckProvesOutcomeDependencyFailure(t *testing.T) {
	ref := predicatefixture.Recovery("codex:exec", "dependency-v1")
	recovery := &recheckInterpreterFixture{ref: ref, target: ref, verdict: task.VerdictCommitted, answer: "answer"}
	store, td, _ := rejectedTaskForRecheck(t, recovery)
	inspection, err := td.Inspect()
	testassert.Must(t, err)
	path := filepath.Join(td.Dir, inspection.Outcome.Payload.Basename)
	testassert.Must(t, os.Rename(path, path+".original"))
	testassert.Must(t, os.Symlink(path+".original", path))

	probe := &prooffixture.DirectoryTrace{Fail: syscall.EIO}
	store.SetFaultInjector(probe)
	available, err := td.RecheckAvailable(recovery)
	store.SetFaultInjector(nil)
	if available || !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, syscall.ELOOP) || len(probe.Dirs) != 0 {
		t.Errorf("offer on unsafe payload = %v, %v with proofs %v", available, err, probe.Dirs)
	}
	requireRefusalPath(t, store, []string{td.Dir}, task.ErrEvidenceFault, func() error {
		result, recheckErr := td.Recheck(recovery)
		if result != nil || errors.Is(recheckErr, task.ErrEvidenceFault) && !errors.Is(recheckErr, syscall.ELOOP) {
			t.Errorf("recheck on unsafe payload = %+v, %v", result, recheckErr)
		}
		return recheckErr
	})
	if recovery.calls.Load() != 0 {
		t.Fatal("recovery ran on an unsafe payload")
	}
}

// A recovery offer reads the cached report without any barrier, while the
// recheck itself proves the rejected source it reassesses before returning.
func TestRecheckOfferSyncsNothingAndRecheckProvesItsSource(t *testing.T) {
	ref := predicatefixture.Recovery("codex:exec", "offer-barrier-v1")
	recovery := &recheckInterpreterFixture{ref: ref, target: ref, verdict: task.VerdictCommitted, answer: "answer"}
	store, td, _ := rejectedTaskForRecheck(t, recovery)
	_, err := td.Recheck(recovery)
	testassert.Must(t, err)

	observed := prooffixture.FailTaskDirectory(td.Dir)
	store.SetFaultInjector(observed)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	if available, availableErr := td.RecheckAvailable(recovery); available || availableErr != nil || len(observed.Barriers()) != 0 {
		t.Fatalf("offer over a cached report = %v, %v with barriers %v; want unavailable and no barrier", available, availableErr, observed.Barriers())
	}
	if result, recheckErr := td.Recheck(recovery); result != nil || !errors.Is(recheckErr, prooferr.ErrUncertainDurability) {
		t.Fatalf("recheck over an unproven source = %+v, %v; want uncertain durability", result, recheckErr)
	}
	observed.Recover()
	observed.Clear()
	_, err = td.Recheck(recovery)
	testassert.Must(t, err)
	var sourceProofs int
	for _, dir := range observed.Barriers() {
		if dir == td.Dir {
			sourceProofs++
		}
	}
	if sourceProofs != 1 {
		t.Fatalf("cached recheck proved the task directory %d times, want once", sourceProofs)
	}
}
