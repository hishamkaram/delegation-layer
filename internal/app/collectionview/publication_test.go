package collectionview_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func TestCollectReturnsCommittedWinnerAndBoundedResponse(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, true)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)

	var stdout, stderr bytes.Buffer
	code := app.Run([]string{"collect", req.TaskID, "--root", store.Root, "--json"}, &stdout, &stderr, app.Dependencies{})
	if code != 0 {
		t.Fatalf("collect exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Publication != task.PublicationCommitted.String() || response.Outcome == nil || response.Payload == nil {
		t.Fatalf("committed publication missing: %+v", response)
	}
	if response.Payload.Basename != "result.txt" || response.Payload.Length != int64(len("answer\n")) {
		t.Fatalf("unexpected payload descriptor: %+v", response.Payload)
	}
	if response.Raw != nil {
		t.Fatalf("collect copied raw output into control response: %+v", response.Raw)
	}
	if stdout.Len() > 16*1024 {
		t.Fatalf("control response is unexpectedly large: %d", stdout.Len())
	}
}

func TestCollectPendingDoesNotAcquireSupervisorAuthority(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)

	var stdout, stderr bytes.Buffer
	code := app.Run([]string{"collect", req.TaskID, "--root", store.Root, "--json"}, &stdout, &stderr, app.Dependencies{})
	if code != 3 {
		t.Fatalf("pending collect exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Pending == nil || response.Pending.Kind != "publication" || response.Admission != task.AdmissionUnknown.String() {
		t.Fatalf("pending publication was not explicit: %+v", response)
	}
	if len(response.Raw) != 2 {
		t.Fatalf("pending publication omitted raw descriptors: %+v", response.Raw)
	}
	for i, name := range []string{"stderr", "stdout"} {
		descriptor := response.Raw[i]
		if descriptor.Path != filepath.Join(td.Dir, "raw", name) || descriptor.Sealed || descriptor.Size != nil || descriptor.SHA256 != "" {
			t.Fatalf("pending publication returned an invalid live descriptor: %+v", descriptor)
		}
	}
	if _, err := td.ReadSubmission(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("collect acquired submission authority: %v", err)
	}
}
