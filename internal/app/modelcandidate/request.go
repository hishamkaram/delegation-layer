package modelcandidate

import (
	"github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/request"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"

	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
)

func Request(store *taskdir.Store, a commandinput.Values, binding *taskconnector.ConnectorContext, catalog commonprovider.Catalog, environment []string, cwd, mode string) (taskspec.TaskRecord, providercandidate.ProfileCandidate, error) {
	id, err := randomid.NewTaskID()
	if err != nil {
		return taskspec.TaskRecord{}, providercandidate.ProfileCandidate{}, failure.WithStage("prepare-model-discovery", err)
	}
	// Inspection records reuse the normalized request identity, but no task is
	// admitted and this marker is never sent to a provider.
	req, err := request.BuildRequest(store.RootID, id, a.Provider, cwd, taskrequest.TaskConfig{Permission: mode, Budget: inspectioncontract.ModelDiscoveryTimeout.String()}, []byte("model discovery"), nil)
	if err != nil {
		return taskspec.TaskRecord{}, providercandidate.ProfileCandidate{}, failure.WithStage("prepare-model-discovery", err)
	}
	req.ConnectorContext = binding.Clone()
	candidate, err := Prepare(catalog, environment, store.Root, req)
	if err != nil {
		return taskspec.TaskRecord{}, providercandidate.ProfileCandidate{}, failure.WithStage("prepare-model-discovery", err)
	}
	return req, candidate, nil
}
