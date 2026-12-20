package request_test

import (
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract/internal/testsupport/selectionfixture"
	schedulerequest "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/request"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/task/reviewtarget"
)

func TestRequestStoresSuppliedOptionsExactlyAsGiven(t *testing.T) {
	accepted := map[string]taskrequest.TaskConfig{
		"omitted":                          {},
		"workspace write":                  {Permission: policy.ModeWorkspaceWrite},
		"unnormalized budget":              {Budget: "90m"},
		"timeout within budget":            {Budget: "30m", NativeTimeout: "30m"},
		"timeout without budget":           {NativeTimeout: "45m"},
		"literal model and effort":         {Model: "provider/model-2.5", Effort: "xhigh"},
		"uncommitted review target":        {ReviewTarget: &reviewtarget.ReviewTarget{Kind: reviewtarget.ReviewTargetUncommitted}},
		"commit review target":             {ReviewTarget: &reviewtarget.ReviewTarget{Kind: reviewtarget.ReviewTargetCommit, Value: "abc123"}},
		"unicode model":                    {Model: "modèle-π"},
		"html-significant review base ref": {ReviewTarget: &reviewtarget.ReviewTarget{Kind: reviewtarget.ReviewTargetBase, Value: "<a>&b"}},
	}
	for name, config := range accepted {
		request := selectionfixture.Options(config)
		encoded, err := schedulerequest.MarshalRequest(request)
		if err != nil {
			t.Errorf("%s rejected: %v", name, err)
			continue
		}
		decoded, err := schedulerequest.DecodeRequest(encoded)
		if err != nil || !reflect.DeepEqual(decoded, request) {
			t.Errorf("%s: stored %+v err=%v, want the supplied request unchanged", name, decoded, err)
		}
	}
}
