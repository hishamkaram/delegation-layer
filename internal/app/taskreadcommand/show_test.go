package taskreadcommand_test

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/readresponse"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskfiles"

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
