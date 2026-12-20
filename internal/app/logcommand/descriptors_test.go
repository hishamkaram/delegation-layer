package logcommand_test

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func TestLogsReturnsLiveAndSealedDescriptors(t *testing.T) {
	t.Run("live", func(t *testing.T) { assertLogDescriptors(t, false) })
	t.Run("sealed", func(t *testing.T) { assertLogDescriptors(t, true) })
}

func TestRunNonJSONEmitsTaskIdentityAndDescriptors(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)

	var stdout, stderr bytes.Buffer
	code := app.Run([]string{"logs", req.TaskID, "--root", store.Root}, &stdout, &stderr, app.Dependencies{ResourceChecker: resourcecheck.Clear()})
	if code != 0 || stderr.Len() != 0 {
		t.Fatalf("non-JSON logs failed: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	output := stdout.String()
	if !strings.Contains(output, "task_id="+req.TaskID) || !strings.Contains(output, "publication=unknown") || !strings.Contains(output, "raw path="+filepath.Join(td.Dir, "raw", "stderr")) {
		t.Fatalf("non-JSON result omitted task identity or descriptors: %q", output)
	}
}

func assertLogDescriptors(t *testing.T, sealed bool) {
	t.Helper()
	store, td, req := lifecyclefixture.NewAppTestTask(t, sealed)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)

	var stdout, stderr bytes.Buffer
	code := app.Run([]string{"logs", req.TaskID, "--root", store.Root, "--json"}, &stdout, &stderr, app.Dependencies{ResourceChecker: resourcecheck.Clear()})
	if code != 0 {
		t.Fatalf("logs exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Raw) != 2 {
		t.Fatalf("unexpected descriptor count: %+v", response.Raw)
	}
	for i, name := range []string{"stderr", "stdout"} {
		descriptor := response.Raw[i]
		if descriptor.Path != filepath.Join(td.Dir, "raw", name) || descriptor.Sealed != sealed {
			t.Fatalf("wrong descriptor: %+v", descriptor)
		}
		if !sealed && (descriptor.Size != nil || descriptor.SHA256 != "") {
			t.Fatalf("live descriptor invented final identity: %+v", descriptor)
		}
		if sealed && (descriptor.Size == nil || descriptor.SHA256 == "") {
			t.Fatalf("sealed descriptor omitted final identity: %+v", descriptor)
		}
	}
}
