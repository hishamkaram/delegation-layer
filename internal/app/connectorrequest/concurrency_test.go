package connectorrequest_test

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/connectorselect"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

func TestConnectorConcurrentPassiveResolveAndLocalCancelConverge(t *testing.T) {
	f := connectorfixture.Open(t)
	owner, err := ownerlease.Acquire(t.Context(), t, f.Task.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	origin, err := controlrecord.MarshalCanonical(f.Origin)
	if err != nil {
		t.Fatal(err)
	}
	type observed struct {
		output []byte
		code   int
	}
	start := make(chan struct{})
	results := make(chan observed, 2)
	control := strings.Repeat("b", 32)
	for _, argv := range [][]string{{"resolve", f.Request.TaskID}, {"cancel", f.Request.TaskID, "--id", control}} {
		go func(args []string) {
			<-start
			deps := connectorDependencies()
			deps.Input = bytes.NewReader(origin)
			args = append(args, "--root", f.Store.Root, "--expected-root", f.RootToken, "--expected-project", f.ProjectToken, "--expected-origin", "-", "--json")
			var stdout, stderr bytes.Buffer
			code := app.Run(args, &stdout, &stderr, deps)
			results <- observed{output: stdout.Bytes(), code: code}
		}(argv)
	}
	close(start)
	// Join both owned callers before any assertion can abort the test and start
	// fixture cleanup while another caller still uses its root.
	observations := []observed{<-results, <-results}
	for _, result := range observations {
		assertConcurrentConnectorResponse(t, result.output, result.code)
	}
	if err = owner.Release(); err != nil {
		t.Fatal(err)
	}
	// Retry the same control identity after owner contention, then passively recover
	// canonical closure. Neither observation nor replay may allocate another stop.
	f.Public(t, invoke, "cancel", f.Request.TaskID, "--id", control)
	response, code := f.Public(t, invoke, "resolve", f.Request.TaskID)
	if code != 0 || response.Connector.ExecutionClosure == nil {
		t.Fatalf("retry did not converge: code=%d response=%+v", code, response)
	}
	stops, err := f.Task.ReadStopRecords()
	if err != nil || len(stops) != 1 || stops[0].Request.RequestID != control {
		t.Fatalf("concurrent replay duplicated stop: %+v %v", stops, err)
	}
}

func TestConnectorPublicReceiptExecutionOptionsMatchCanonicalRequest(t *testing.T) {
	f := connectorfixture.Open(t)
	response, code := f.Public(t, invoke, "resolve", f.Request.TaskID)
	if code != 0 || response.Connector.Receipt == nil {
		t.Fatalf("receipt missing: code=%d response=%+v", code, response)
	}
	options := response.Connector.Receipt.ExecutionOptions
	if options.Provider != f.Request.Provider || options.Permission != f.Request.Mode || options.BudgetNanoseconds != f.Request.BudgetNanos {
		t.Fatalf("receipt changed execution options: %+v", options)
	}
	for _, selection := range []struct {
		got       connectorselect.RequestedSelection
		requested string
	}{{options.Model, f.Request.RequestedConfig.Model}, {options.Effort, f.Request.RequestedConfig.Effort}} {
		if selection.requested == "" {
			if selection.got.Kind != connectorselect.SelectionNativeDefault || selection.got.Value != "" {
				t.Fatalf("native default falsely resolved: %+v", selection.got)
			}
		} else if selection.got.Kind != connectorselect.SelectionExplicit || selection.got.Value != selection.requested {
			t.Fatalf("requested selection changed: %+v", selection.got)
		}
	}
	data, err := json.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(f.Request.CanonicalCwd)) || bytes.Contains(data, []byte("brief")) {
		t.Fatalf("receipt execution metadata leaked private content: %s", data)
	}
}

func assertConcurrentConnectorResponse(t *testing.T, output []byte, code int) {
	t.Helper()
	var response controlresponse.Envelope
	if err := json.Unmarshal(output, &response); err != nil {
		t.Fatalf("invalid concurrent response %q: %v", output, err)
	}
	if code != 0 && code != 3 {
		t.Fatalf("concurrent control failed: code=%d response=%+v", code, response)
	}
	if response.Connector != nil && response.Connector.ExecutionClosure != nil {
		t.Fatal("busy lifetime yielded closure proof")
	}
}

func TestConnectorPublic64MiBResultVerifiesWithinDefaultDeadline(t *testing.T) {
	f := connectorfixture.Open(t)
	const pattern = "0123456789abcdef"
	outcome := connectorfixture.Commit(t, f.Task, strings.Repeat(pattern, 4<<20))
	descriptor, err := controlrecord.MarshalCanonical(outcome.Payload)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "descriptor.json")
	testfile.Write(t, path, descriptor)
	started := time.Now()
	response, code := f.Public(t, invoke, "result", "read", f.Request.TaskID, "--expected-descriptor", path, "--offset", "67108848", "--limit", "16")
	elapsed := time.Since(started)
	if code != 0 || response.Connector.ResultRange == nil {
		t.Fatalf("64MiB verification failed after %s: code=%d response=%+v", elapsed, code, response)
	}
	verified := response.Connector.ResultRange
	if string(verified.Data) != pattern || !verified.EOF || verified.NextOffset != 64<<20 || verified.Descriptor != outcome.Payload {
		t.Fatalf("64MiB range changed descriptor/bytes: %+v", verified)
	}
	t.Logf("public 64MiB whole-result verification and 16-byte range: %s (default control deadline %s)", elapsed, commandinput.DefaultConnectorControlTimeout)
}
