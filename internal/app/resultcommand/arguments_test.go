package resultcommand_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	taskcollectattempt "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collectattempt"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/readresponse"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskfiles"

	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/resultread"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestTaskReadResultArgumentsAcceptDescriptorSources(t *testing.T) {
	for _, source := range []string{"-", filepath.Join(t.TempDir(), "descriptor.json")} {
		t.Run(source, func(t *testing.T) {
			args := resultReadArgumentsForTest("/state", strings.Repeat("a", 64), strings.Repeat("b", 32), source, 0, 65536)
			parsed, err := app.ParseArguments(args)
			if err != nil {
				t.Fatalf("valid public result arguments rejected before descriptor I/O: %v", err)
			}
			if parsed.TaskRead.DescriptorFile != source || parsed.TaskRead.Request.Descriptor != nil {
				t.Fatal("argument validation read or substituted the caller's runtime descriptor")
			}
		})
	}
}

func TestTaskReadResultArgumentsRetainDescriptorAndRangeRefusals(t *testing.T) {
	for _, test := range []struct {
		name, source string
		offset       int64
		limit        int
	}{
		{name: "missing descriptor", limit: 65536},
		{name: "relative descriptor", source: "descriptor.json", limit: 65536},
		{name: "negative offset", source: "-", offset: -1, limit: 65536},
		{name: "zero limit", source: "-"},
		{name: "oversize limit", source: "-", limit: 65537},
	} {
		t.Run(test.name, func(t *testing.T) {
			args := resultReadArgumentsForTest("/state", strings.Repeat("a", 64), strings.Repeat("b", 32), test.source, test.offset, test.limit)
			if _, err := app.ParseArguments(args); err == nil {
				t.Fatal("invalid descriptor source or range was accepted")
			}
		})
	}
}

func TestPublicTaskReadResultReturnsVerifiedBytesAndPositivePayloadEOF(t *testing.T) {
	store, td, request := lifecyclefixture.NewAppTestTask(t, true)
	outcome, err := taskcollectattempt.CollectAttemptContext(t.Context(), td, predicateref.FixturePredicateRef())
	if err != nil {
		t.Fatal(err)
	}
	const expected = "answer\n"
	if outcome.Payload.Length != int64(len(expected)) || outcome.Payload.SHA256 != taskdigest.ComputeSHA256([]byte(expected)) {
		t.Fatal("completed fixture did not publish the independent positive payload")
	}
	if err = store.EnableConnectorContext(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	root, err := store.RootTokenContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	descriptor, err := controlrecord.MarshalCanonical(outcome.Payload)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "descriptor.json")
	if err = os.WriteFile(path, descriptor, 0o600); err != nil {
		t.Fatal(err)
	}
	before := taskfiles.Snapshot(t, td.Dir)
	for _, test := range []struct {
		name, source string
		start, end   int
		limit        int
		eof          bool
	}{
		{name: "stdin first range", source: "-", end: 2, limit: 2},
		{name: "file final range", source: path, start: 2, end: len(expected), limit: 65536, eof: true},
		{name: "stdin exact positive payload EOF", source: "-", start: len(expected), end: len(expected), limit: 65536, eof: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			args := resultReadArgumentsForTest(store.Root, root, request.TaskID, test.source, int64(test.start), test.limit)
			page := readPublicResultRangeForTest(t, args, descriptor, request.TaskID)
			if page.Descriptor != outcome.Payload || page.Offset != int64(test.start) || page.NextOffset != int64(test.end) || page.EOF != test.eof || string(page.Data) != expected[test.start:test.end] {
				t.Fatalf("public result bytes/descriptor/EOF changed: %+v", page)
			}
		})
	}
	if after := taskfiles.Snapshot(t, td.Dir); !reflect.DeepEqual(before, after) {
		t.Fatal("public result reads changed immutable accepted task evidence")
	}
}

func readPublicResultRangeForTest(t *testing.T, args []string, descriptor []byte, taskID string) *resultread.Range {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := app.RunContext(t.Context(), args, &stdout, &stderr, app.Dependencies{Input: bytes.NewReader(descriptor)})
	var response controlresponse.Envelope
	if err := readresponse.Decode(stdout.Bytes(), &response); err != nil {
		t.Fatalf("public result exit=%d stderr=%s stdout=%s: %v", code, stderr.Bytes(), stdout.Bytes(), err)
	}
	if code != 0 || response.TaskRead == nil || response.TaskRead.ResultRange == nil || response.TaskRead.TaskID != taskID {
		t.Fatalf("public result range missing: %+v exit=%d", response, code)
	}
	return response.TaskRead.ResultRange
}

func resultReadArgumentsForTest(root, guard, id, descriptor string, offset int64, limit int) []string {
	return []string{"task-read", "result", id, "--root", root, "--expected-root", guard, "--expected-descriptor", descriptor, "--offset", strconv.FormatInt(offset, 10), "--limit", strconv.Itoa(limit), "--json"}
}

func TestPublicTaskReadResultStillRejectsInvalidRuntimeDescriptor(t *testing.T) {
	store, _, request := lifecyclefixture.NewAppTestTask(t, false)
	if err := store.EnableConnectorContext(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	root, err := store.RootTokenContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, input, stage string }{
		{"zero length", `{"basename":"result.txt","length":0,"sha256":"` + strings.Repeat("a", 64) + `"}`, "request"},
		{"unknown field", `{"basename":"result.txt","length":1,"sha256":"` + strings.Repeat("a", 64) + `","unknown":true}`, "descriptor"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := resultReadArgumentsForTest(store.Root, root, request.TaskID, "-", 0, 65536)
			code := app.RunContext(t.Context(), args, &stdout, &stderr, app.Dependencies{Input: strings.NewReader(test.input)})
			var response controlresponse.Envelope
			if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
				t.Fatalf("runtime descriptor refusal had no public JSON: exit=%d stdout=%s stderr=%s: %v", code, stdout.Bytes(), stderr.Bytes(), err)
			}
			if code == 0 || response.Failure == nil || response.TaskRead != nil && response.TaskRead.ResultRange != nil {
				t.Fatalf("invalid runtime descriptor released a result: exit=%d response=%+v", code, response)
			}
			if response.Failure.Code != "invalid_request" || response.Failure.Stage != test.stage {
				t.Fatalf("descriptor validation failed at an unrelated boundary: %+v", response.Failure)
			}
		})
	}
}
