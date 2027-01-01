package taskreadcommand_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/readresponse"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskfiles"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func TestPublicTaskReadShowsLocalTaskWithoutForgedOrigin(t *testing.T) {
	store, td, request := lifecyclefixture.NewAppTestTask(t, true)
	if err := store.EnableConnectorContext(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	root, err := store.RootTokenContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	before := taskfiles.Snapshot(t, td.Dir)
	var stdout, stderr bytes.Buffer
	code := app.RunContext(t.Context(), []string{"task-read", "show", request.TaskID, "--root", store.Root, "--expected-root", root, "--json"}, &stdout, &stderr, app.Dependencies{})
	var response controlresponse.Envelope
	if err := readresponse.Decode(stdout.Bytes(), &response); err != nil {
		t.Fatalf("public task-read exit=%d stderr=%s stdout=%s: %v", code, stderr.Bytes(), stdout.Bytes(), err)
	}
	if code != 0 || response.TaskRead == nil || response.TaskRead.Task == nil || response.TaskRead.Task.Request.Origin != nil || response.TaskRead.Task.Request.TaskID != request.TaskID {
		t.Fatalf("local task read lost identity or forged origin: %+v exit=%d", response, code)
	}
	if after := taskfiles.Snapshot(t, td.Dir); !reflect.DeepEqual(before, after) {
		t.Fatal("task-read published or modified task records")
	}
}

// A connector read names what stops it, and never the path that it was given.
func TestARefusedConnectorReadSaysWhatToChange(t *testing.T) {
	store, _, request := lifecyclefixture.NewAppTestTask(t, true)
	plain, guard := t.TempDir(), strings.Repeat("a", 64)
	absent := filepath.Join(plain, "none.json")
	oversized, repeated := filepath.Join(plain, "oversized.json"), filepath.Join(plain, "repeated.json")
	if err := errors.Join(os.WriteFile(oversized, bytes.Repeat([]byte(" "), controlrecord.MaxControlRecordSize+1), 0o600), os.WriteFile(repeated, []byte(`{"version":1,"version":1}`), 0o600)); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		argv               []string
		code, reason, want string
	}{
		"connector not enabled": {[]string{"task-read", "show", request.TaskID, "--root", store.Root, "--expected-root", guard}, "unsupported_feature", "connector_not_enabled", "delegate context enable-connector --help"},
		"open root":             {[]string{"task-read", "show", request.TaskID, "--root", looseRoot(t), "--expected-root", guard}, "observation_failed", "state_root_unsafe", "chmod 700"},
		"missing request":       {[]string{"native-read", "schedules", "--root", store.Root, "--expected-root", guard, "--request", absent}, "invalid_request", "input_file_not_found", "Check its path"},
		"directory request":     {[]string{"native-read", "schedules", "--root", store.Root, "--expected-root", guard, "--request", plain}, "invalid_request", "input_file_not_regular", "Pass a file"},
		"oversized request":     {[]string{"native-read", "schedules", "--root", store.Root, "--expected-root", guard, "--request", oversized}, "invalid_request", "input_too_large", "larger than 1 MiB"},
		"repeated field":        {[]string{"native-read", "schedules", "--root", store.Root, "--expected-root", guard, "--request", repeated}, "invalid_request", "input_json_invalid", "repeated"},
		"request below a file":  {[]string{"native-read", "schedules", "--root", store.Root, "--expected-root", guard, "--request", repeated + "/none"}, "invalid_request", "input_unreadable", "Check that its path"},
	} {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := app.RunContext(t.Context(), append(test.argv, "--json"), &stdout, &stderr, app.Dependencies{})
			var response controlresponse.Envelope
			if err := readresponse.Decode(stdout.Bytes(), &response); err != nil {
				t.Fatalf("exit %d, %s: %v", code, stdout.Bytes(), err)
			}
			failure := response.Failure
			if code != 1 || failure == nil || failure.Code != test.code || failure.ReasonCode != test.reason || !strings.Contains(response.Error, test.want) || strings.Contains(stdout.String(), plain) {
				t.Fatalf("exit %d, failure %+v, error %q", code, failure, response.Error)
			}
		})
	}
}

func looseRoot(t *testing.T) string {
	t.Helper()
	store, _, _ := lifecyclefixture.NewAppTestTask(t, false)
	if err := os.Chmod(store.Root, 0o755); err != nil {
		t.Fatal(err)
	}
	return store.Root
}
