package evaluation

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/internal/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/internal/framing"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/internal/testsupport/framefixture"
)

const (
	testRootID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	testSpec   = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	testMeta   = "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
)

func TestPredicateReferenceAndContractDigest(t *testing.T) {
	ref := Predicate().Reference()
	want := predicateref.PredicateRef{Adapter: fakeprovider.Provider, Mode: fakeprovider.Mode, Version: fakeprovider.Version, SHA256: "8f42ad8ce7677acab2f694c1e014a918edaf8ae8fac7a4bbbdc51603c6adbe93"}
	if ref != want {
		t.Fatalf("reference = %+v, want %+v", ref, want)
	}
	if taskdigest.ComputeSHA256([]byte(fakeprovider.Contract())) != ref.SHA256 || !strings.HasSuffix(fakeprovider.Contract(), "\n") {
		t.Fatal("contract digest or terminator changed")
	}
}

func TestPredicateSuccessPreservesDecodedChunksExactly(t *testing.T) {
	stdout := framefixture.Session(framefixture.TaskID, "conv-1") + framefixture.Answer(framefixture.TaskID, "first\n") + framefixture.Answer(framefixture.TaskID, "☃\\tail") + framefixture.Result(framefixture.TaskID, "conv-1", true)
	interp, answer, err := evaluateFixture(t, stdout, "ordinary diagnostic\n", func(seal *exitrecord.ProviderExitRecord) {})
	if err != nil {
		t.Fatal(err)
	}
	if interp.Verdict != task.VerdictCommitted || interp.Refusal != "" {
		t.Fatalf("interpretation = %+v", interp)
	}
	if string(answer) != "first\n☃\\tail" {
		t.Fatalf("answer = %q", answer)
	}
	if interp.Session == nil || *interp.Session != (tasksession.SessionIdentity{Provider: fakeprovider.Provider, ConversationID: "conv-1"}) {
		t.Fatalf("session = %+v", interp.Session)
	}
}

func TestPredicateRefusalPrecedence(t *testing.T) {
	valid := framefixture.Session(framefixture.TaskID, "conv-1") + framefixture.Answer(framefixture.TaskID, "answer") + framefixture.Result(framefixture.TaskID, "conv-1", true)
	cases := []struct {
		name   string
		stdout string
		stderr string
		mutate func(*exitrecord.ProviderExitRecord)
		want   string
	}{
		{name: "start failure", stdout: valid, mutate: func(s *exitrecord.ProviderExitRecord) {
			s.InvocationState, s.Error, s.ExitCode = exitrecord.InvocationStartFailed, "launch failed", 7
		}, want: "start_failed: launch failed"},
		{name: "capture error", stdout: valid, mutate: func(s *exitrecord.ProviderExitRecord) { s.Error, s.ExitCode = "capture failed", 7 }, want: "capture_error: capture failed"},
		{name: "nonzero exit", stdout: valid, mutate: func(s *exitrecord.ProviderExitRecord) { s.ExitCode = 7 }, want: "provider_exit: 7"},
		{name: "stderr marker", stdout: valid, stderr: "prefixDELEGATE_FIXTURE_ERRORsuffix", want: "stderr_error"},
		{name: "stdout semantic", stdout: framefixture.Session(framefixture.TaskID, "conv-1") + `{"type":"wat","task_id":"` + framefixture.TaskID + `"}` + "\n", want: "malformed_output"},
		{name: "missing session", stdout: "", want: "missing_session"},
		{name: "missing result", stdout: framefixture.Session(framefixture.TaskID, "conv-1") + framefixture.Answer(framefixture.TaskID, "answer"), want: "missing_result"},
		{name: "empty answer", stdout: framefixture.Session(framefixture.TaskID, "conv-1") + framefixture.Answer(framefixture.TaskID, " \t\n") + framefixture.Result(framefixture.TaskID, "conv-1", true), want: "empty_answer"},
		{name: "commit", stdout: valid, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			interp, answer, err := evaluateFixture(t, tc.stdout, tc.stderr, tc.mutate)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if interp.Verdict != task.VerdictCommitted || interp.Refusal != "" {
					t.Fatalf("interpretation = %+v", interp)
				}
				return
			}
			if interp.Verdict != task.VerdictRejected || interp.Refusal != tc.want || strings.HasSuffix(interp.Refusal, "\n") {
				t.Fatalf("interpretation = %+v, answer prefix=%q", interp, answer)
			}
		})
	}
}

func TestPredicateSchemaAndIdentityFaults(t *testing.T) {
	valid := framefixture.Session(framefixture.TaskID, "conv-1") + framefixture.Answer(framefixture.TaskID, "answer") + framefixture.Result(framefixture.TaskID, "conv-1", true)
	cases := []struct {
		name   string
		stdout string
		input  func(*predicate.Input)
		want   string
	}{
		{name: "empty frame", stdout: "\n", want: "malformed_output"},
		{name: "truncated frame", stdout: strings.TrimSuffix(valid, "\n"), want: "malformed_output"},
		{name: "invalid utf8", stdout: string([]byte{'{', '\n', 0xff, '\n'}), want: "malformed_output"},
		{name: "non object", stdout: "[]\n", want: "malformed_output"},
		{name: "duplicate key", stdout: `{"type":"session","type":"session","task_id":"` + framefixture.TaskID + `","session_id":"conv-1"}` + "\n", want: "malformed_output"},
		{name: "unknown field", stdout: `{"type":"session","task_id":"` + framefixture.TaskID + `","session_id":"conv-1","extra":1}` + "\n", want: "malformed_output"},
		{name: "wrong case field", stdout: `{"Type":"session","task_id":"` + framefixture.TaskID + `","session_id":"conv-1"}` + "\n", want: "malformed_output"},
		{name: "missing field", stdout: `{"type":"session","task_id":"` + framefixture.TaskID + `"}` + "\n", want: "malformed_output"},
		{name: "null field", stdout: `{"type":"session","task_id":"` + framefixture.TaskID + `","session_id":null}` + "\n", want: "malformed_output"},
		{name: "trailing json", stdout: `{"type":"session","task_id":"` + framefixture.TaskID + `","session_id":"conv-1"}{}` + "\n", want: "malformed_output"},
		{name: "wrong type", stdout: `{"type":"session","task_id":7,"session_id":"conv-1"}` + "\n", want: "malformed_output"},
		{name: "oversize frame", stdout: strings.Repeat("x", framing.MaxBytes+1) + "\n", want: "malformed_output"},
		{name: "task mismatch", stdout: framefixture.Session(framefixture.TaskID, "conv-1") + framefixture.Answer("cccccccccccccccccccccccccccccccc", "answer") + framefixture.Result(framefixture.TaskID, "conv-1", true), want: "task_identity_mismatch"},
		{name: "session format", stdout: framefixture.Session(framefixture.TaskID, "bad/id") + framefixture.Answer(framefixture.TaskID, "answer") + framefixture.Result(framefixture.TaskID, "bad/id", true), want: "session_identity_mismatch"},
		{name: "expected session mismatch", stdout: valid, input: func(in *predicate.Input) {
			in.ExpectedSession = tasksession.SessionExpectation{Required: true, ID: "other"}
		}, want: "session_identity_mismatch"},
		{name: "recorded session mismatch", stdout: valid, input: func(in *predicate.Input) {
			in.RecordedSession = &tasksession.SessionIdentity{Provider: fakeprovider.Provider, ConversationID: "other"}
		}, want: "session_identity_mismatch"},
		{name: "duplicate session", stdout: framefixture.Session(framefixture.TaskID, "conv-1") + framefixture.Session(framefixture.TaskID, "conv-1") + framefixture.Answer(framefixture.TaskID, "answer") + framefixture.Result(framefixture.TaskID, "conv-1", true), want: "duplicate_session"},
		{name: "conflicting session after result", stdout: framefixture.Session(framefixture.TaskID, "conv-1") + framefixture.Answer(framefixture.TaskID, "answer") + framefixture.Result(framefixture.TaskID, "conv-1", true) + framefixture.Session(framefixture.TaskID, "conv-2"), want: "session_identity_mismatch"},
		{name: "late session after result", stdout: framefixture.Answer(framefixture.TaskID, "answer") + framefixture.Result(framefixture.TaskID, "conv-1", true) + framefixture.Session(framefixture.TaskID, "conv-1"), want: "session_identity_mismatch"},
		{name: "result before session", stdout: framefixture.Result(framefixture.TaskID, "conv-1", true) + framefixture.Session(framefixture.TaskID, "conv-1") + framefixture.Answer(framefixture.TaskID, "answer"), want: "session_identity_mismatch"},
		{name: "event after result", stdout: framefixture.Session(framefixture.TaskID, "conv-1") + framefixture.Answer(framefixture.TaskID, "answer") + framefixture.Result(framefixture.TaskID, "conv-1", true) + framefixture.Answer(framefixture.TaskID, "late"), want: "event_after_result"},
		{name: "provider failure", stdout: framefixture.Session(framefixture.TaskID, "conv-1") + framefixture.Answer(framefixture.TaskID, "answer") + framefixture.Result(framefixture.TaskID, "conv-1", false), want: "provider_failure"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			interp, _, err := evaluateFixtureWithInput(t, tc.stdout, "", tc.input)
			if err != nil {
				t.Fatal(err)
			}
			if interp.Verdict != task.VerdictRejected || interp.Refusal != tc.want {
				t.Fatalf("interpretation = %+v, want refusal %q", interp, tc.want)
			}
		})
	}
}

func TestPredicateReadsBothStreamsAndHandlesLargeTotalOutput(t *testing.T) {
	var stdout strings.Builder
	stdout.WriteString(framefixture.Session(framefixture.TaskID, "conv-1"))
	for i := 0; i < 40; i++ {
		stdout.WriteString(framefixture.Answer(framefixture.TaskID, strings.Repeat("x", 32*1024)))
	}
	stdout.WriteString(framefixture.Result(framefixture.TaskID, "conv-1", true))
	stderr := strings.Repeat("e", 2*1024*1024)
	interp, answer, err := evaluateFixtureWithReaders(t, &chunkReader{data: []byte(stdout.String()), size: 1}, &chunkReader{data: []byte(stderr), size: 17}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if interp.Verdict != task.VerdictCommitted || len(answer) != 40*32*1024 {
		t.Fatalf("verdict=%+v answer=%d", interp, len(answer))
	}
}

func TestPredicateFindsSplitStderrMarkerAndValidatesFrameBoundary(t *testing.T) {
	valid := framefixture.Session(framefixture.TaskID, "conv-1") + framefixture.Answer(framefixture.TaskID, "answer") + framefixture.Result(framefixture.TaskID, "conv-1", true)
	marker := []byte("prefix" + diagnostic.Marker + "suffix")
	interp, _, err := evaluateFixtureWithReaders(t, &chunkReader{data: []byte(valid), size: framing.MaxBytes}, &chunkReader{data: marker, size: len("prefix") + 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if interp.Verdict != task.VerdictRejected || interp.Refusal != "stderr_error" {
		t.Fatalf("interpretation=%+v", interp)
	}

	base := len(strings.TrimSuffix(framefixture.Answer(framefixture.TaskID, ""), "\n"))
	boundary := strings.Repeat("a", framing.MaxBytes-base)
	interp, _, err = evaluateFixture(t, framefixture.Session(framefixture.TaskID, "conv-1")+framefixture.Answer(framefixture.TaskID, boundary)+framefixture.Result(framefixture.TaskID, "conv-1", true), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if interp.Verdict != task.VerdictCommitted {
		t.Fatalf("exact frame boundary interpretation=%+v", interp)
	}
}

func TestPredicateInfrastructureErrorsSupersedeSemanticFaults(t *testing.T) {
	readFailure := errors.New("source read failed")
	evidence := testEvidence{streams: map[predicate.Stream]io.Reader{
		predicate.Stdout: bytes.NewBufferString(framefixture.Session(framefixture.TaskID, "conv-1") + framefixture.Answer(framefixture.TaskID, "answer")),
		predicate.Stderr: &failingReader{data: []byte("DELEGATE_FIXTURE_ERROR"), err: readFailure},
	}}
	seal := validSeal(framefixture.TaskID, Predicate().Reference())
	var answer bytes.Buffer
	_, err := Predicate().Evaluate(predicate.Input{Seal: seal}, evidence, &answer)
	if !errors.Is(err, readFailure) {
		t.Fatalf("error=%v, want source read error", err)
	}

	writeFailure := errors.New("sink write failed")
	evidence = testEvidence{streams: map[predicate.Stream]io.Reader{
		predicate.Stdout: bytes.NewBufferString(framefixture.Session(framefixture.TaskID, "conv-1") + framefixture.Answer(framefixture.TaskID, "answer") + framefixture.Result(framefixture.TaskID, "conv-1", true)),
		predicate.Stderr: bytes.NewBufferString("marker DELEGATE_FIXTURE_ERROR"),
	}}
	_, err = Predicate().Evaluate(predicate.Input{Seal: seal}, evidence, failingWriter{err: writeFailure})
	if !errors.Is(err, writeFailure) {
		t.Fatalf("error=%v, want sink write error", err)
	}
}

func TestPredicateRejectsSealReferenceMismatch(t *testing.T) {
	_, _, err := evaluateFixture(t, "", "", func(s *exitrecord.ProviderExitRecord) { s.Predicate.Version = "1" })
	if !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("error=%v, want identity mismatch", err)
	}
}

func evaluateFixture(t *testing.T, stdout, stderr string, mutate func(*exitrecord.ProviderExitRecord)) (taskinterpretation.Interpretation, []byte, error) {
	t.Helper()
	return evaluateFixtureWithReaders(t, bytes.NewBufferString(stdout), bytes.NewBufferString(stderr), mutate)
}

func evaluateFixtureWithInput(t *testing.T, stdout, stderr string, alter func(*predicate.Input)) (taskinterpretation.Interpretation, []byte, error) {
	t.Helper()
	return evaluateWithInput(t, bytes.NewBufferString(stdout), bytes.NewBufferString(stderr), alter, nil)
}

func evaluateFixtureWithReaders(t *testing.T, stdout, stderr io.Reader, alter func(*exitrecord.ProviderExitRecord)) (taskinterpretation.Interpretation, []byte, error) {
	t.Helper()
	return evaluateWithInput(t, stdout, stderr, nil, alter)
}

func evaluateWithInput(t *testing.T, stdout, stderr io.Reader, alterInput func(*predicate.Input), alterSeal func(*exitrecord.ProviderExitRecord)) (taskinterpretation.Interpretation, []byte, error) {
	t.Helper()
	seal := validSeal(framefixture.TaskID, Predicate().Reference())
	if alterSeal != nil {
		alterSeal(&seal)
	}
	input := predicate.Input{Seal: seal}
	if alterInput != nil {
		alterInput(&input)
	}
	evidence := testEvidence{streams: map[predicate.Stream]io.Reader{predicate.Stdout: stdout, predicate.Stderr: stderr}}
	var answer bytes.Buffer
	interp, err := Predicate().Evaluate(input, evidence, &answer)
	return interp, answer.Bytes(), err
}

func validSeal(taskID string, ref predicateref.PredicateRef) exitrecord.ProviderExitRecord {
	raw := []rawmanifest.RawManifestEntry{
		{Path: "raw/stderr", SHA256: taskdigest.ComputeSHA256(nil)},
		{Path: "raw/stdout", SHA256: taskdigest.ComputeSHA256(nil)},
	}
	manifest, err := controlrecord.MarshalCanonical(raw)
	if err != nil {
		panic(err)
	}
	return exitrecord.ProviderExitRecord{SchemaVersion: task.SchemaVersion, RootID: testRootID, TaskID: taskID, SpecSHA256: testSpec, MetaSHA256: testMeta, InvocationState: exitrecord.InvocationStarted, Predicate: ref, RawManifest: raw, ManifestSHA256: taskdigest.ComputeSHA256(manifest), ClosedAt: "2026-09-13T00:00:00Z"}
}

type testEvidence struct {
	streams map[predicate.Stream]io.Reader
}

func (e testEvidence) Read(stream predicate.Stream, consume func(io.Reader) error) error {
	reader, ok := e.streams[stream]
	if !ok {
		return errors.New("missing test stream")
	}
	return consume(reader)
}

type chunkReader struct {
	data []byte
	size int
	off  int
}

func (r *chunkReader) Read(p []byte) (int, error) {
	if r.off == len(r.data) {
		return 0, io.EOF
	}
	n := r.size
	if n > len(p) {
		n = len(p)
	}
	if n > len(r.data)-r.off {
		n = len(r.data) - r.off
	}
	copy(p[:n], r.data[r.off:r.off+n])
	r.off += n
	return n, nil
}

type failingReader struct {
	data []byte
	done bool
	err  error
}

func (r *failingReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, r.err
	}
	n := copy(p, r.data)
	r.done = true
	return n, r.err
}

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }
