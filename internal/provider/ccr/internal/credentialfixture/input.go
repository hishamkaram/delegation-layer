package credentialfixture

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
)

func Input(t *testing.T, reference predicateref.PredicateRef, code int, stdout, stderr string) (predicate.Input, *Evidence) {
	t.Helper()
	manifest := []rawmanifest.RawManifestEntry{
		{Path: "raw/stderr", Size: int64(len(stderr)), SHA256: taskdigest.ComputeSHA256([]byte(stderr))},
		{Path: "raw/stdout", Size: int64(len(stdout)), SHA256: taskdigest.ComputeSHA256([]byte(stdout))},
	}
	data, err := controlrecord.MarshalCanonical(manifest)
	if err != nil {
		t.Fatal(err)
	}
	seal := exitrecord.ProviderExitRecord{
		SchemaVersion: task.SchemaVersion, RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32),
		SpecSHA256: strings.Repeat("c", 64), MetaSHA256: strings.Repeat("d", 64),
		InvocationState: exitrecord.InvocationStarted, ExitCode: code, Predicate: reference,
		ProviderExecutable: "/fixture/ccr", ProviderVersion: "fixture", ProviderSHA256: taskdigest.ComputeSHA256([]byte("fixture CCR")),
		RawManifest: manifest, ManifestSHA256: taskdigest.ComputeSHA256(data), ClosedAt: "2026-10-15T00:00:00Z",
	}
	return predicate.Input{Seal: seal}, &Evidence{stdout: stdout, stderr: stderr}
}

type Evidence struct {
	stdout    string
	stderr    string
	ReadError error
}

func (e *Evidence) Read(stream predicate.Stream, consume func(io.Reader) error) error {
	if e.ReadError != nil {
		return e.ReadError
	}
	switch stream {
	case predicate.Stdout:
		return consume(strings.NewReader(e.stdout))
	case predicate.Stderr:
		return consume(strings.NewReader(e.stderr))
	default:
		return fmt.Errorf("unexpected evidence stream %d", stream)
	}
}
