package dispatchresult

import (
	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/admissioncleanup"
)

func Failure(result DispatchResult, phase DispatchPhase, stage string, err error) DispatchResult {
	result.Phase, result.Failure = phase, admissionfailure.WithStage(stage, err)
	return result
}

func (result DispatchResult) Err() error {
	err := result.Failure
	if result.Existing != nil {
		err = result.Existing.Err()
	}
	if result.Creation != nil {
		err = result.Creation.Err()
	}
	if result.Workspace != nil {
		err = admissioncleanup.JoinClose(err, result.Workspace.AbortError)
		err = admissioncleanup.JoinClose(err, result.Workspace.DescriptionError)
		err = admissioncleanup.JoinClose(err, result.Workspace.CloseError)
	}
	return admissioncleanup.JoinClose(err, result.StoreCloseError)
}
