package connectorselect

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskpermission "github.com/hishamkaram/delegation-layer/internal/task/permission"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestConnectorExecutionOptionsProjectOnlyCanonicalRequestedValues(t *testing.T) {
	request := taskspec.TaskRecord{Provider: "codex:exec", Mode: "workspace-write", BudgetNanos: 1500000001, CanonicalCwd: "/private/canary-project", RequestedConfig: taskrequest.TaskConfig{Model: "chosen-model", Effort: "high", NativeTimeout: "private-canary-timeout"}}
	projected := executionOptions(request)
	if projected.Provider != request.Provider || projected.Permission != request.Mode || projected.BudgetNanoseconds != 1500000001 {
		t.Fatalf("execution values changed: %+v", projected)
	}
	if projected.Model.Kind != SelectionExplicit || projected.Model.Value != "chosen-model" || projected.Effort.Value != "high" {
		t.Fatalf("requested selections changed: %+v", projected)
	}
	data, err := json.Marshal(projected)
	if err != nil {
		t.Fatal(err)
	}
	requireLegacyExecutionJSON(t, data)
	request.RequestedConfig.Model, request.RequestedConfig.Effort = "", ""
	projected = executionOptions(request)
	if projected.Model.Kind != SelectionNativeDefault || projected.Model.Value != "" || projected.Effort.Kind != SelectionNativeDefault {
		t.Fatalf("omitted request claimed a resolved default: %+v", projected)
	}
	request.RequestedConfig.Interactive = true
	data, err = json.Marshal(executionOptions(request))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(`"interactive":true`)) {
		t.Fatalf("canonical interactive request was omitted: %s", data)
	}
}

func requireLegacyExecutionJSON(t *testing.T, data []byte) {
	t.Helper()
	if bytes.Contains(data, []byte("canary")) {
		t.Fatalf("private request fields leaked: %s", data)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	legacy := `{"provider":"codex:exec","permission":"workspace-write","budget_nanoseconds":1500000001,"model":{"kind":"explicit","value":"chosen-model"},"effort":{"kind":"explicit","value":"high"}}`
	if string(data) != legacy {
		t.Fatalf("legacy false execution JSON changed: %s", data)
	}
	if len(fields) != 5 {
		t.Fatalf("unexpected execution metadata fields: %s", data)
	}
}

func TestPermissionReceiptDistinguishesUnrecordedFromOmittedAndExplicit(t *testing.T) {
	for _, tc := range []struct {
		name, mode string
		intent     *taskpermission.PermissionIntent
		want       string
	}{
		{name: "legacy ambiguous", mode: "read-only"},
		{name: "new default", mode: "unrestricted", intent: &taskpermission.PermissionIntent{Policy: "gateway-v2"}, want: `"permission_intent":{"policy":"gateway-v2","requested":""}`},
		{name: "new explicit", mode: "read-only", intent: &taskpermission.PermissionIntent{Policy: "gateway-v2", Requested: "read-only"}, want: `"permission_intent":{"policy":"gateway-v2","requested":"read-only"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := taskspec.TaskRecord{Mode: tc.mode, RequestedConfig: taskrequest.TaskConfig{Permission: tc.mode, PermissionIntent: tc.intent, Budget: "1s"}, BudgetNanos: 1000000000}
			options := executionOptions(request)
			if options.Permission != tc.mode {
				t.Fatal("known effective permission lost")
			}
			data, err := controlrecord.MarshalCanonical(options)
			if err != nil {
				t.Fatal(err)
			}
			if tc.intent == nil {
				if options.PermissionIntent != nil || bytes.Contains(data, []byte("permission_intent")) {
					t.Fatal("legacy provenance invented")
				}
				return
			}
			if options.PermissionIntent == tc.intent || !bytes.Contains(data, []byte(tc.want)) {
				t.Fatalf("receipt lost requested omission/override: %s", data)
			}
		})
	}
}
