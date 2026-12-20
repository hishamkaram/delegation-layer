package testsupport

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	opconfig "github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/runcontract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

const (
	RootID  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	TaskID  = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	Session = "ses_01J9K7P2E5S8V1Z3B2C4D6F8G0"
)

func ProfileRequest(mode string) taskspec.TaskRecord {
	return taskspec.TaskRecord{
		RootID: RootID, TaskID: TaskID, Provider: opconfig.ProviderOpenCodeRun, Mode: mode,
		CanonicalCwd: "/workspace with spaces", BriefLength: 12, BudgetNanos: int64(120 * time.Second),
		RequestedConfig: taskrequest.TaskConfig{Permission: mode, Effort: "default", Budget: "2m0s"},
	}
}

func ValidSeal(stdout []byte, mode string) exitrecord.ProviderExitRecord {
	manifest := []rawmanifest.RawManifestEntry{
		{Path: "raw/stderr", Size: 0, SHA256: taskdigest.ComputeSHA256(nil)},
		{Path: "raw/stdout", Size: int64(len(stdout)), SHA256: taskdigest.ComputeSHA256(stdout)},
	}
	data, err := controlrecord.MarshalCanonical(manifest)
	if err != nil {
		panic(err)
	}
	return exitrecord.ProviderExitRecord{
		SchemaVersion:   task.SchemaVersion,
		RootID:          RootID,
		TaskID:          TaskID,
		SpecSHA256:      strings.Repeat("c", 64),
		MetaSHA256:      strings.Repeat("d", 64),
		InvocationState: exitrecord.InvocationStarted,
		ExitCode:        0,
		Predicate:       runcontract.ReferenceForMode(mode),
		RawManifest:     manifest,
		ManifestSHA256:  taskdigest.ComputeSHA256(data),
		ClosedAt:        "2026-09-16T00:00:00Z",
	}
}

type Evidence struct {
	Stdout       []byte
	Stderr       []byte
	StdoutReader io.Reader
	StderrReader io.Reader
}

func (e *Evidence) Read(stream predicate.Stream, consume func(io.Reader) error) error {
	reader := io.Reader(bytes.NewReader(e.Stderr))
	if stream == predicate.Stdout {
		reader = bytes.NewReader(e.Stdout)
		if e.StdoutReader != nil {
			reader = e.StdoutReader
		}
	} else if stream == predicate.Stderr && e.StderrReader != nil {
		reader = e.StderrReader
	}
	return consume(reader)
}

type ErrorReader struct {
	Data []byte
	Err  error
	off  int
}

func (r *ErrorReader) Read(buffer []byte) (int, error) {
	if r.off < len(r.Data) {
		n := copy(buffer, r.Data[r.off:])
		r.off += n
		return n, nil
	}
	return 0, r.Err
}

func (r *ErrorReader) ReadAt(buffer []byte, offset int64) (int, error) {
	if offset < 0 || offset >= int64(len(r.Data)) {
		return 0, r.Err
	}
	n := copy(buffer, r.Data[offset:])
	if n < len(buffer) {
		return n, r.Err
	}
	return n, nil
}

type FailingWriter struct{ Err error }

func (w *FailingWriter) Write([]byte) (int, error) { return 0, w.Err }

func AssertInt(t *testing.T, name string, got *int64, want int64) {
	t.Helper()
	if got == nil || *got != want {
		t.Fatalf("%s=%v want=%d", name, got, want)
	}
}

type CountingWriter struct{ Count, Max int }

func (w *CountingWriter) Write(data []byte) (int, error) {
	w.Count += len(data)
	if len(data) > w.Max {
		w.Max = len(data)
	}
	return len(data), nil
}

func InitializeResult(id int, resume bool) string {
	sessionCapabilities := `{"close":{},"fork":{},"list":{}}`
	if resume {
		sessionCapabilities = `{"close":{},"fork":{},"list":{},"resume":{}}`
	}
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"promptCapabilities":{"image":true},"sessionCapabilities":%s,"_meta":{"opencode/child-session-updates":true}},"authMethods":[{"id":"opencode-login","name":"Login","description":"fixture"}],"agentInfo":{"name":"OpenCode","version":"2.0.32"}}}`, id, sessionCapabilities)
}
