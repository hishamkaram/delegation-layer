package modeldiscovery

import (
	"encoding/json"
	"fmt"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"
	supervisorgroup "github.com/hishamkaram/delegation-layer/internal/supervisor/group"
	supervisorrunnerrepair "github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Inspect owns the prepared client through pending work, including a client
// returned alongside a preparation error.
func Inspect(store *taskdir.Store, candidate providercandidate.ProfileCandidate, supervisor *pueue.Client, queueRepairRunner string, prepareErr error, inspect func(*pueue.Client, bool) (json.RawMessage, error)) (result providermodels.ModelCatalog, resultErr error) {
	// The owner takes the client even when preparation also returned an error:
	// a bootstrap probe may leave a live client behind that only it may close.
	supervisorOwner, err := supervisorclient.AcquireClient(supervisor, prepareErr)
	defer func() {
		resultErr = JoinCloseFailure(resultErr, "close-supervisor", supervisorOwner.CloseAfterPending(resultErr))
	}()
	if err != nil {
		return providermodels.ModelCatalog{}, err
	}
	supervisor = supervisorOwner.Client()
	inspectionGroupReady := false
	if candidate.Inspection != nil {
		if groupErr := supervisorgroup.EnsureInspectionGroup(store, supervisor, inspectioncontract.ModelDiscoveryTimeout); groupErr != nil {
			return providermodels.ModelCatalog{}, admissionfailure.WithStage("start-supervisor", fmt.Errorf("prepare inspection supervisor before model discovery: %w", groupErr))
		}
		inspectionGroupReady = true
	}
	if queueRepairRunner != "" {
		if repairErr := supervisorrunnerrepair.EnsurePrivateQueuedRunnerRepair(store, supervisor, queueRepairRunner); repairErr != nil {
			return providermodels.ModelCatalog{}, admissionfailure.WithStage("start-supervisor", fmt.Errorf("repair queued task runner paths before model discovery: %w", repairErr))
		}
	}
	facts, err := inspect(supervisor, inspectionGroupReady)
	if err != nil {
		return providermodels.ModelCatalog{}, admissionfailure.WithStage("inspect-provider", err)
	}
	if err = json.Unmarshal(facts, &result); err != nil {
		return result, admissionfailure.WithStage("finalize-provider", err)
	}
	return result, admissionfailure.WithStage("finalize-provider", providermodels.ValidateModelCatalog(result))
}
