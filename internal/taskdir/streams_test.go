package taskdir

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/predicatefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

func TestEvidenceRecordViewsExpireWithCallback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stdout")
	if err := os.WriteFile(path, []byte("first\nsecond\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	evidence := &sealedEvidence{streams: map[predicate.Stream]sealedStream{predicate.Stdout: {file: file, size: 13}}}
	var retained io.ReaderAt
	err = evidence.Read(predicate.Stdout, func(reader io.Reader) error {
		var ok bool
		retained, ok = reader.(io.ReaderAt)
		if !ok {
			return errors.New("scoped evidence does not support record views")
		}
		if _, readErr := io.Copy(io.Discard, reader); readErr != nil {
			return readErr
		}
		var record [6]byte
		n, readErr := retained.ReadAt(record[:], 6)
		if readErr != nil {
			return readErr
		}
		if n != 6 || string(record[:]) != "second" {
			return errors.New("record offset was affected by sequential reads")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var late [1]byte
	if _, err = retained.ReadAt(late[:], 0); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("retained view still readable: %v", err)
	}
	if err = evidence.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestEvidenceTruncationCannotBecomeSemanticRejection(t *testing.T) {
	for _, random := range []bool{false, true} {
		t.Run(fmt.Sprint(random), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "stdout")
			if err := os.WriteFile(path, []byte("complete evidence"), 0o600); err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			evidence := &sealedEvidence{streams: map[predicate.Stream]sealedStream{predicate.Stdout: {file: file, size: 17}}}
			if err = os.Truncate(path, 3); err != nil {
				t.Fatal(err)
			}
			err = evidence.Read(predicate.Stdout, func(reader io.Reader) error {
				return swallowTruncatedEvidence(t, reader, random)
			})
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("evidence callback lost fault: %v", err)
			}
			if err = evidence.Close(); !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("evidence close lost fault: %v", err)
			}
		})
	}
}

func swallowTruncatedEvidence(t *testing.T, reader io.Reader, random bool) error {
	t.Helper()
	var data [17]byte
	var readErr error
	if random {
		at, ok := reader.(io.ReaderAt)
		if !ok {
			return errors.New("random-access reader missing")
		}
		_, readErr = at.ReadAt(data[:], 0)
	} else {
		_, readErr = io.ReadFull(reader, data[:])
	}
	if !errors.Is(readErr, io.ErrUnexpectedEOF) {
		t.Errorf("read error=%v", readErr)
	}
	// Deliberately swallow the adapter-visible fault. Core must retain it.
	return nil
}

type interpreterFixture struct {
	ref      predicateref.PredicateRef
	evaluate func(predicate.Input, predicate.Evidence, io.Writer) (taskinterpretation.Interpretation, error)
}

func (f interpreterFixture) Reference() predicateref.PredicateRef { return f.ref }
func (f interpreterFixture) Evaluate(input predicate.Input, evidence predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	return f.evaluate(input, evidence, out)
}

func streamInterpreter(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	err := raw.Read(predicate.Stdout, func(r io.Reader) error { _, err := io.Copy(out, r); return err })
	return taskinterpretation.Interpretation{Verdict: task.VerdictCommitted}, err
}

func interpreterTask(t *testing.T, fn func(predicate.Input, predicate.Evidence, io.Writer) (taskinterpretation.Interpretation, error), raw string) (*Store, *TaskDir) {
	t.Helper()
	ref := predicatefixture.Source()
	registry, err := predicate.New(predicate.FixtureV1(), interpreterFixture{ref: ref, evaluate: fn})
	testassert.Must(t, err)
	s, err := InitStoreWithPredicates(filepath.Join(t.TempDir(), "state"), registry)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, s.Close()) })
	req, meta, brief := taskfixture.Input(t, s.RootID)
	meta.Predicate = ref
	td, err := s.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	permit := executionfixture.Consume(t, td.PrepareStart)
	testassert.Must(t, td.WriteRawFiles(raw, "stderr tail"))
	_, err = td.Seal(exitrecord.InvocationStarted, 0, "", ref)
	testassert.Must(t, err)
	testassert.Must(t, permit.Release())
	return s, td
}

func collectInterpreter(t *testing.T, td *TaskDir) *taskoutcome.OutcomeRecord {
	t.Helper()
	out, cleanup, err := td.Collect(predicatefixture.Source())
	testassert.Must(t, err)
	testassert.Must(t, cleanup)
	if out == nil {
		t.Fatal("missing outcome")
	}
	return out
}

func TestRegisteredInterpretationStreamsBeyondControlLimit(t *testing.T) {
	answer := strings.Repeat("large-answer\n", 100000)
	_, td := interpreterTask(t, streamInterpreter, answer)
	out := collectInterpreter(t, td)
	if out.Payload.Length != int64(len(answer)) || out.Payload.SHA256 != taskdigest.ComputeSHA256([]byte(answer)) {
		t.Fatal("streamed answer changed")
	}
	if !bytes.Equal(testfiles.Read(t, filepath.Join(td.Dir, "result.txt")), []byte(answer)) {
		t.Fatal("payload changed")
	}
}

func TestUnknownInterpreterCannotDemoteWinner(t *testing.T) {
	s, td := interpreterTask(t, streamInterpreter, "answer")
	winner := collectInterpreter(t, td)
	// Side metadata is optional after a valid terminal outcome.
	testfiles.Write(t, filepath.Join(td.Dir, "provider.ref.json"), []byte("malformed"))
	empty, err := predicate.New()
	testassert.Must(t, err)
	reopened, err := OpenStoreWithPredicates(s.Root, empty)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, reopened.Close()) }()
	fresh, err := reopened.OpenTask(td.TaskID)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, fresh.Close()) }()
	out, cleanup, err := fresh.Collect(predicatefixture.Source())
	testassert.Must(t, err)
	testassert.Must(t, cleanup)
	if !taskoutcome.CompareOutcomes(winner, out) {
		t.Fatal("missing interpreter demoted winner")
	}
}

func TestUnknownInterpreterDoesNotStageCandidate(t *testing.T) {
	s, td := interpreterTask(t, streamInterpreter, "answer")
	empty, err := predicate.New()
	testassert.Must(t, err)
	reopened, err := OpenStoreWithPredicates(s.Root, empty)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, reopened.Close()) }()
	fresh, err := reopened.OpenTask(td.TaskID)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, fresh.Close()) }()
	out, cleanup, err := fresh.Collect(predicatefixture.Source())
	testassert.Must(t, cleanup)
	if out != nil || !errors.Is(err, task.ErrIncompatiblePredicate) {
		t.Fatalf("unknown reference result: %v %v", out, err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "result.txt"))
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "outcome.json"))
	entries, err := os.ReadDir(td.Dir)
	testassert.Must(t, err)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "stage.") {
			t.Fatal("unknown interpreter created stage")
		}
	}
}

func TestSemanticRejectionDiscardsAnswerPrefix(t *testing.T) {
	fn := func(_ predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
		if _, err := io.WriteString(out, "not final"); err != nil {
			return taskinterpretation.Interpretation{}, err
		}
		// A parser can convert its callback's semantic syntax error into its contract
		// refusal. Storage must retain only actual stream I/O faults as fatal.
		err := raw.Read(predicate.Stdout, func(io.Reader) error { return errors.New("malformed provider syntax") })
		if err == nil {
			return taskinterpretation.Interpretation{}, errors.New("test callback did not run")
		}
		return taskinterpretation.Interpretation{Verdict: task.VerdictRejected, Refusal: "invalid_output"}, nil
	}
	_, td := interpreterTask(t, fn, "malformed")
	out := collectInterpreter(t, td)
	if out.Verdict != task.VerdictRejected || string(testfiles.Read(t, filepath.Join(td.Dir, "publish.reject"))) != "invalid_output" {
		t.Fatal("refusal did not replace private answer prefix")
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "result.txt"))
}

func TestInterpreterCannotRetainReaderOrWriter(t *testing.T) {
	var heldReader io.Reader
	var heldWriter io.Writer
	fn := func(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
		heldWriter = out
		err := raw.Read(predicate.Stdout, func(r io.Reader) error { heldReader = r; _, e := io.Copy(out, r); return e })
		return taskinterpretation.Interpretation{Verdict: task.VerdictCommitted}, err
	}
	_, td := interpreterTask(t, fn, "answer")
	collectInterpreter(t, td)
	if _, err := heldReader.Read(make([]byte, 1)); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("reader escaped callback: %v", err)
	}
	if _, err := heldWriter.Write([]byte("later")); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("writer escaped evaluation: %v", err)
	}
}

func TestEvidenceCallbacksAllowNestedAndSequentialReads(t *testing.T) {
	var held io.Reader
	fn := func(_ predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
		var first, nested, sequential []byte
		err := raw.Read(predicate.Stdout, func(outer io.Reader) error {
			held = outer
			var err error
			first, err = io.ReadAll(outer)
			if err != nil {
				return err
			}
			return raw.Read(predicate.Stdout, func(inner io.Reader) error {
				var err error
				nested, err = io.ReadAll(inner)
				return err
			})
		})
		if err != nil {
			return taskinterpretation.Interpretation{}, err
		}
		if err = raw.Read(predicate.Stdout, func(reader io.Reader) error {
			var readErr error
			sequential, readErr = io.ReadAll(reader)
			return readErr
		}); err != nil {
			return taskinterpretation.Interpretation{}, err
		}
		if !bytes.Equal(first, nested) || !bytes.Equal(first, sequential) {
			return taskinterpretation.Interpretation{}, errors.New("nested or sequential evidence read changed bytes")
		}
		_, err = out.Write(first)
		return taskinterpretation.Interpretation{Verdict: task.VerdictCommitted}, err
	}
	_, td := interpreterTask(t, fn, "nested evidence")
	collectInterpreter(t, td)
	if _, err := held.Read(make([]byte, 1)); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("callback reader remained usable: %v", err)
	}
}

func TestPayloadWriterExpiresAtEvaluationReturn(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	stage, err := td.newPayloadStage("result.txt")
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, stage.discard()) })
	stage.expire()
	if _, err = stage.Write([]byte("late")); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("expired writer accepted bytes: %v", err)
	}
}

func TestInterpreterCannotIgnorePayloadWriteFailure(t *testing.T) {
	fn := func(_ predicate.Input, _ predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
		if _, err := out.Write([]byte("prefix")); err == nil {
			return taskinterpretation.Interpretation{}, errors.New("expected injected write failure")
		}
		return taskinterpretation.Interpretation{Verdict: task.VerdictRejected, Refusal: "semantic_refusal"}, nil
	}
	s, td := interpreterTask(t, fn, "answer")
	s.SetFaultInjector(stagefixture.Track("result.txt", "write"))
	out, cleanup, err := td.Collect(predicatefixture.Source())
	testassert.Must(t, cleanup)
	if err == nil || out != nil {
		t.Fatal("ignored stage failure published")
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "outcome.json"))
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "publish.reject"))
}

func TestHeldEvidenceFailureCannotBeConvertedIntoRefusal(t *testing.T) {
	fn := func(_ predicate.Input, raw predicate.Evidence, _ io.Writer) (taskinterpretation.Interpretation, error) {
		held, ok := raw.(*sealedEvidence)
		if !ok {
			return taskinterpretation.Interpretation{}, errors.New("unexpected evidence type")
		}
		if err := held.streams[predicate.Stdout].file.Close(); err != nil {
			return taskinterpretation.Interpretation{}, err
		}
		if err := raw.Read(predicate.Stdout, func(r io.Reader) error { _, e := io.Copy(io.Discard, r); return e }); err == nil {
			return taskinterpretation.Interpretation{}, errors.New("read unexpectedly succeeded")
		}
		return taskinterpretation.Interpretation{Verdict: task.VerdictRejected, Refusal: "not an evidence fault"}, nil
	}
	_, td := interpreterTask(t, fn, "answer")
	out, cleanup, err := td.Collect(predicatefixture.Source())
	testassert.Must(t, cleanup)
	if err == nil || out != nil {
		t.Fatal("evidence read/close failure converted to rejection")
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "outcome.json"))
}

func TestInterpreterSeesVerifiedHeldDescriptors(t *testing.T) {
	var td *TaskDir
	fn := func(_ predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
		path := filepath.Join(td.Dir, "raw", "stdout")
		saved := filepath.Join(td.Dir, "raw", "held")
		if err := os.Rename(path, saved); err != nil {
			return taskinterpretation.Interpretation{}, err
		}
		if err := os.WriteFile(path, []byte("other inode"), 0o600); err != nil {
			return taskinterpretation.Interpretation{}, err
		}
		err := raw.Read(predicate.Stdout, func(r io.Reader) error { _, e := io.Copy(out, r); return e })
		err = errors.Join(err, os.Remove(path), os.Rename(saved, path))
		return taskinterpretation.Interpretation{Verdict: task.VerdictCommitted}, err
	}
	_, td = interpreterTask(t, fn, "sealed original")
	collectInterpreter(t, td)
	if string(testfiles.Read(t, filepath.Join(td.Dir, "result.txt"))) != "sealed original" {
		t.Fatal("parser reopened ambient raw path")
	}
}

func TestInvalidRawRefusesBeforeInterpreter(t *testing.T) {
	called := false
	fn := func(i predicate.Input, e predicate.Evidence, w io.Writer) (taskinterpretation.Interpretation, error) {
		called = true
		return streamInterpreter(i, e, w)
	}
	_, td := interpreterTask(t, fn, "sealed")
	testfiles.Write(t, filepath.Join(td.Dir, "raw", "stdout"), []byte("changed"))
	out, cleanup, err := td.Collect(predicatefixture.Source())
	testassert.Must(t, cleanup)
	if out != nil || !errors.Is(err, task.ErrEvidenceFault) || called {
		t.Fatalf("invalid raw reached parser: %v %v %v", out, err, called)
	}
}
