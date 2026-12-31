package settings

import (
	"errors"
	"testing"

	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxoutcome "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/outcome"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestConfirmComparesOnlyWhatWasRequested(t *testing.T) {
	for name, test := range map[string]struct {
		mode, model, effort string
		reported            Reported
		want                error
	}{
		"defaults accept any model and effort": {mode: cxcontract.Mode, reported: Reported{Sandbox: "readOnly", Model: "any", Effort: "low"}},
		"default effort is not a request":      {mode: cxcontract.Mode, effort: "default", reported: Reported{Sandbox: "readOnly", Effort: "low"}},
		"everything matches":                   {mode: cxcontract.WorkspaceWriteMode, model: "m", effort: "high", reported: Reported{Sandbox: "workspaceWrite", Model: "m", Effort: "high"}},
		"full access":                          {mode: cxcontract.UnrestrictedMode, reported: Reported{Sandbox: "dangerFullAccess"}},
		"wider sandbox":                        {mode: cxcontract.Mode, reported: Reported{Sandbox: "workspaceWrite"}, want: cxoutcome.ErrSandboxUnconfirmed},
		"narrower sandbox":                     {mode: cxcontract.WorkspaceWriteMode, reported: Reported{Sandbox: "readOnly"}, want: cxoutcome.ErrSandboxUnconfirmed},
		"no sandbox report":                    {mode: cxcontract.Mode, want: cxoutcome.ErrSandboxUnconfirmed},
		"full access refused":                  {mode: cxcontract.UnrestrictedMode, reported: Reported{Sandbox: "workspaceWrite"}, want: cxoutcome.ErrFullAccessUnconfirmed},
		"another model":                        {mode: cxcontract.Mode, model: "m", reported: Reported{Sandbox: "readOnly", Model: "n"}, want: cxoutcome.ErrModelUnconfirmed},
		"no model report":                      {mode: cxcontract.Mode, model: "m", reported: Reported{Sandbox: "readOnly"}, want: cxoutcome.ErrModelUnconfirmed},
		"another effort":                       {mode: cxcontract.Mode, effort: "high", reported: Reported{Sandbox: "readOnly", Effort: "low"}, want: cxoutcome.ErrEffortUnconfirmed},
		"unknown mode":                         {mode: "future", reported: Reported{Sandbox: "readOnly"}, want: cxoutcome.ErrSandboxUnconfirmed},
	} {
		t.Run(name, func(t *testing.T) {
			request := taskspec.TaskRecord{Mode: test.mode, RequestedConfig: taskrequest.TaskConfig{Model: test.model, Effort: test.effort}}
			if err := Confirm(request, test.reported); !errors.Is(err, test.want) {
				t.Fatalf("err=%v, want %v", err, test.want)
			}
		})
	}
}
