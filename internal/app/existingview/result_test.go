package existingview

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/failure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/existingtask"
)

func TestExistingProjectionPreservesPrimaryThenTaskClose(t *testing.T) {
	primary := errors.New("profile refused")
	for _, closeFault := range []error{nil, errors.New("task close failed"), providercontract.ErrAuthenticationBlocked} {
		response := controlresponse.New("dispatch")
		response.Status = "created"
		result, exitCode, resultErr := Result(response, "fixture", existingtask.ExistingTaskResult{Stage: existingtask.ExistingProfile, Failure: primary, TaskCloseError: closeFault})
		wantCode := 2
		wantErr := primary
		if closeFault != nil {
			wantCode = 1
			wantErr = errors.Join(primary, closeFault)
		}
		if exitCode != wantCode || result.Status != "created" || result.Error != wantErr.Error() {
			t.Fatalf("existing closure changed primary classification or order: %+v", result)
		}
		var stage *failure.StageError
		if !errors.As(resultErr, &stage) || stage.Stage() != "existing-task" || !errors.Is(resultErr, primary) {
			t.Fatalf("lost existing-task stage or causes: %v", resultErr)
		}
	}
}
