package recordedturn

import (
	"os"
	"testing"

	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/preparedbytes"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordedcase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordedoutput"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	tasktaskmeta "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"
)

type Seed struct {
	Case                             recordedcase.Case
	PredecessorID, Workspace, Runner string
	Supervisor                       *pueue.Client
	Catalog                          commonprovider.Catalog
}

func (f Seed) Create(t *testing.T, store *taskdir.Store) (string, map[string][]byte) {
	t.Helper()
	brief := []byte("continue the recorded provider session")
	request, err := admissionrequest.BuildRequest(store.RootID, f.PredecessorID, f.Case.Provider, f.Workspace, taskrequest.TaskConfig{
		Permission: f.Case.Mode, Budget: "1m0s", Model: f.Case.Model,
	}, brief, nil)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := f.Catalog.Candidate(request, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	profile, err := admissionprofile.ProfileForAdmission(candidate, request, true)
	if err != nil {
		t.Fatal(err)
	}
	meta := tasktaskmeta.NewMeta(request, profile, f.Supervisor.Binding(), f.Runner, metarecord.RunnerOwnershipManaged, "recorded-environment-test")
	session, err := f.Case.Session(store.RootID, f.PredecessorID)
	if err != nil {
		t.Fatal(err)
	}
	td, err := store.CreateTask(f.PredecessorID, &request, brief, &meta)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	output := recordedoutput.Turn{Case: f.Case, Session: session, Workspace: f.Workspace}
	output.Seal(t, td, meta.Predicate)
	return session, preparedbytes.Read(t, td.Dir)
}
