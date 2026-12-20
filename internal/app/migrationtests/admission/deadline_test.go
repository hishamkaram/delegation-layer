package admission

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/inspectiontasks"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func TestInspectionDeadlineIsOperationalDispatchFailure(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	request := inspectionfixture.NewInspectionRequest(t, store)
	briefPath := filepath.Join(request.CanonicalCwd, "brief.md")
	testfile.Write(t, briefPath, []byte("inspection brief"))
	var stdout, stderr bytes.Buffer
	code := app.Run([]string{
		"dispatch", "--budget", "1m", "--json", "--root", store.Root,
		"--provider", request.Provider, "--brief", briefPath,
		"--cwd", request.CanonicalCwd, "--id", request.TaskID,
	}, &stdout, &stderr, app.Dependencies{
		ResourceChecker: resourcecheck.Clear(),
		PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
			return providercandidate.ProfileCandidate{}, errors.Join(errors.New("inspection preparation"), inspectioncontract.ErrAdmissionExpired)
		},
	})
	if code != 1 || stderr.Len() != 0 {
		t.Fatalf("deadline exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.TaskID != request.TaskID || response.Admission != "unknown" || response.Outcome != nil {
		t.Fatalf("deadline invented terminal authority: %+v", response)
	}
	inspectiontasks.RequireNone(t, store)
}
