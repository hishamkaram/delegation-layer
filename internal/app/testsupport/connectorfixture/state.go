package connectorfixture

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"

	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type State struct {
	Store                   *taskdir.Store
	Task                    *taskdir.TaskDir
	Request                 *taskspec.TaskRecord
	Origin                  taskorigin.GatewayOrigin
	RootToken, ProjectToken string
}

func Open(t *testing.T) *State {
	t.Helper()
	store, ordinary, _ := lifecyclefixture.NewAppTestTask(t, false)
	original, meta, err := ordinary.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	if err = store.EnableConnectorContext(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	root, err := store.RootTokenContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.OriginBarrierContext(t.Context(), "gateway", "initial", "", "generation", root)
	if err != nil {
		t.Fatal(err)
	}
	inventory, err := store.OriginInventoryContext(t.Context(), "gateway", "generation", "", 10, root)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.OriginReopenContext(t.Context(), "gateway", "initial", "generation", inventory.CompletenessReceipt, root)
	if err != nil {
		t.Fatal(err)
	}
	project, err := projectdir.Observe(t.Context(), original.CanonicalCwd)
	if err != nil {
		t.Fatal(err)
	}
	token, err := projecttoken.Encode(project)
	if err != nil {
		t.Fatal(err)
	}
	origin := taskorigin.GatewayOrigin{GatewayID: "gateway", AdmissionGeneration: "generation", OperationID: "operation", PrincipalRef: "principal", GatewayRequestSHA256: strings.Repeat("a", 64)}
	request := *original
	request.TaskID, request.Origin, request.ConnectorContext = strings.Repeat("d", 32), &origin, &taskconnector.ConnectorContext{RootToken: root, Project: project}
	proposed := *meta
	proposed.TaskID = request.TaskID
	td, err := store.CreateTaskContext(t.Context(), request.TaskID, &request, []byte("brief"), &proposed)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return &State{Store: store, Task: td, Request: &request, Origin: origin, RootToken: root, ProjectToken: token}
}

func (f *State) Public(t *testing.T, invoke func([]string, io.Reader, io.Writer, io.Writer) int, args ...string) (controlresponse.Envelope, int) {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(f.Origin)
	if err != nil {
		t.Fatal(err)
	}
	input := bytes.NewReader(data)
	args = append(args, "--root", f.Store.Root, "--expected-root", f.RootToken, "--expected-project", f.ProjectToken, "--expected-origin", "-", "--json")
	var stdout, stderr bytes.Buffer
	code := invoke(args, input, &stdout, &stderr)
	var response controlresponse.Envelope
	if err = json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("public response exit=%d stderr=%q output=%q: %v", code, stderr.String(), stdout.String(), err)
	}
	return response, code
}
