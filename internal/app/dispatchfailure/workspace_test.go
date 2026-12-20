package dispatchfailure_test

import (
	"testing"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"

	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
)

func TestWorkspaceFailureCodesKeepProviderFailuresSeparate(t *testing.T) {
	cases := []struct {
		err  error
		code string
	}{
		{workspace.ErrReleased, "workspace_released"},
		{workspace.ErrPending, "workspace_busy"},
		{workspace.ErrBusy, "workspace_busy"},
		{workspace.ErrIdentity, "workspace_identity_changed"},
	}
	for _, candidate := range cases {
		t.Run(candidate.code+"/"+candidate.err.Error(), func(t *testing.T) {
			failure := dispatchfailure.Classify(admissionfailure.WithStage("prepare-workspace", candidate.err), "not_created")
			if failure.Code != candidate.code || failure.Stage != "prepare-workspace" {
				t.Fatalf("incorrect failure boundary: %+v", failure)
			}
		})
	}
}
