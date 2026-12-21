package resultcommand_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/turnfixture"

	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestOrdinaryResultReadPages(t *testing.T) {
	store, directory, request := lifecyclefixture.NewAppTestTask(t, false)
	answer := strings.Repeat("abcdefgh", 2200)
	outcome := connectorfixture.Commit(t, directory, answer)
	descriptor := filepath.Join(t.TempDir(), "descriptor.json")
	data, err := controlrecord.MarshalCanonical(outcome.Payload)
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, descriptor, data)
	run := func(offset, limit string) (controlresponse.Envelope, int) {
		t.Helper()
		return ordinaryResultPublic(t, store.Root, request.TaskID, descriptor, "--offset", offset, "--limit", limit)
	}
	var combined []byte
	for _, page := range []struct {
		offset, limit string
		start, end    int
		eof           bool
	}{
		{"0", "8192", 0, 8192, false},
		{"8192", "8192", 8192, 16384, false},
		{"16384", "8192", 16384, len(answer), true},
		{"17600", "8192", len(answer), len(answer), true},
	} {
		response, code := run(page.offset, page.limit)
		if code != 0 || response.ResultRange == nil || response.Connector != nil || response.Publication != "committed" || response.Outcome == nil {
			t.Fatalf("ordinary page code=%d response=%+v", code, response)
		}
		got := response.ResultRange
		if string(got.Data) != answer[page.start:page.end] || got.NextOffset != int64(page.end) || got.EOF != page.eof || got.Descriptor != outcome.Payload {
			t.Fatalf("incorrect page: %+v", got)
		}
		combined = append(combined, got.Data...)
	}
	if string(combined) != answer {
		t.Fatal("paged payload does not reconstruct committed answer")
	}
}

func TestOrdinaryResultReadRejectsDescriptorAndHiddenCorruption(t *testing.T) {
	store, directory, request := lifecyclefixture.NewAppTestTask(t, false)
	answer := "answer and hidden tail"
	outcome := connectorfixture.Commit(t, directory, answer)
	descriptor := filepath.Join(t.TempDir(), "descriptor.json")
	run := func() (controlresponse.Envelope, int) {
		t.Helper()
		return ordinaryResultPublic(t, store.Root, request.TaskID, descriptor, "--offset", "0", "--limit", "6")
	}
	wrong := outcome.Payload
	wrong.SHA256 = strings.Repeat("0", 64)
	data, err := controlrecord.MarshalCanonical(wrong)
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, descriptor, data)
	response, code := run()
	if code != 2 || response.ResultRange != nil || response.Connector != nil {
		t.Fatalf("descriptor mismatch released bytes: code=%d response=%+v", code, response)
	}
	data, err = controlrecord.MarshalCanonical(outcome.Payload)
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, descriptor, data)
	payload := []byte(answer)
	payload[len(payload)-1] ^= 1
	testfile.Write(t, filepath.Join(directory.Dir, outcome.Payload.Basename), payload)
	response, code = run()
	if code == 0 || response.ResultRange != nil || response.Connector != nil {
		t.Fatalf("undisplayed corruption released bytes: code=%d response=%+v", code, response)
	}
}

func ordinaryResultPublic(t *testing.T, root, id, descriptor string, options ...string) (controlresponse.Envelope, int) {
	t.Helper()
	args := []string{"result", "read", id, "--root", root, "--expected-descriptor", descriptor, "--json"}
	args = append(args, options...)
	var stdout, stderr bytes.Buffer
	code := app.Run(args, &stdout, &stderr, app.Dependencies{Environment: []string{}})
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("result code=%d stdout=%q stderr=%q: %v", code, stdout.String(), stderr.String(), err)
	}
	return response, code
}

func TestOrdinaryResultReadRefusesMissingPendingAndGuardedTasks(t *testing.T) {
	store, directory, request := lifecyclefixture.NewAppTestTask(t, false)
	descriptor := filepath.Join(t.TempDir(), "descriptor.json")
	testfile.Write(t, descriptor, []byte(`{"basename":"publish.answer","length":0,"sha256":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"}`))
	for _, id := range []string{request.TaskID, strings.Repeat("f", 32)} {
		response, code := ordinaryResultPublic(t, store.Root, id, descriptor)
		if code == 0 || response.ResultRange != nil || response.Connector != nil {
			t.Fatalf("noncommitted result released bytes: code=%d response=%+v", code, response)
		}
	}
	if _, err := directory.ReadSubmission(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("passive result created submission: %v", err)
	}
	missingRoot := filepath.Join(t.TempDir(), "absent")
	response, code := ordinaryResultPublic(t, missingRoot, request.TaskID, descriptor)
	if code == 0 || response.ResultRange != nil {
		t.Fatalf("missing root read succeeded: %+v", response)
	}
	if _, err := os.Lstat(missingRoot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("result initialized root: %v", err)
	}
	guarded := connectorfixture.Open(t)
	outcome := connectorfixture.Commit(t, guarded.Task, "guarded result")
	data, err := controlrecord.MarshalCanonical(outcome.Payload)
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, descriptor, data)
	response, code = ordinaryResultPublic(t, guarded.Store.Root, guarded.Request.TaskID, descriptor)
	if code != 2 || response.ResultRange != nil || response.Connector != nil {
		t.Fatalf("ordinary read downgraded connector: code=%d response=%+v", code, response)
	}
}

func TestOrdinaryResultReadRejectsPartialGuardsAndInvalidRanges(t *testing.T) {
	root := filepath.Join(t.TempDir(), "absent")
	for _, options := range [][]string{
		{"--expected-root", "root"},
		{"--expected-project", "project"},
		{"--expected-origin", "origin.json"},
		{"--expected-spec-sha256", strings.Repeat("a", 64)},
		{"--expected-workspace", "workspace"},
		{"--relative-project", "project"},
		{"--offset", "-1"},
		{"--limit", "0"},
		{"--limit", "65537"},
	} {
		args := []string{"result", "read", strings.Repeat("a", 32), "--root", root, "--expected-descriptor", "missing-descriptor.json", "--json"}
		args = append(args, options...)
		var stdout, stderr bytes.Buffer
		code := app.Run(args, &stdout, &stderr, app.Dependencies{Environment: []string{}})
		if code != 2 || stdout.Len() != 0 || stderr.Len() == 0 {
			t.Fatalf("invalid arguments accepted: %v code=%d stdout=%q stderr=%q", options, code, stdout.String(), stderr.String())
		}
	}
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid read initialized root: %v", err)
	}
}

func TestOrdinaryResultReadRefusesRejectedPublication(t *testing.T) {
	store, directory, request := lifecyclefixture.NewAppTestTask(t, false)
	turnfixture.SealRejected(t, directory)
	outcome, cleanupErr, err := directory.Collect(predicateref.FixturePredicateRef())
	if err = errors.Join(err, cleanupErr); err != nil {
		t.Fatal(err)
	}
	if outcome == nil || outcome.Verdict != task.VerdictRejected {
		t.Fatalf("fixture not rejected: %+v", outcome)
	}
	descriptor := filepath.Join(t.TempDir(), "descriptor.json")
	data, err := controlrecord.MarshalCanonical(outcome.Payload)
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, descriptor, data)
	response, code := ordinaryResultPublic(t, store.Root, request.TaskID, descriptor)
	if code != 2 || response.ResultRange != nil || response.Connector != nil {
		t.Fatalf("rejected result returned bytes: code=%d response=%+v", code, response)
	}
}
