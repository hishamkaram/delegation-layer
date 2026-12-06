package taskdir

import (
	"bytes"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestPermissionReceiptDistinguishesUnrecordedFromOmittedAndExplicit(t *testing.T) {
	for _, tc := range []struct {
		name, mode string
		intent     *task.PermissionIntent
		want       string
	}{
		{name: "legacy ambiguous", mode: "read-only"},
		{name: "new default", mode: "unrestricted", intent: &task.PermissionIntent{Policy: "gateway-v2"}, want: `"permission_intent":{"policy":"gateway-v2","requested":""}`},
		{name: "new explicit", mode: "read-only", intent: &task.PermissionIntent{Policy: "gateway-v2", Requested: "read-only"}, want: `"permission_intent":{"policy":"gateway-v2","requested":"read-only"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := task.TaskRecord{Mode: tc.mode, RequestedConfig: task.TaskConfig{Permission: tc.mode, PermissionIntent: tc.intent, Budget: "1s"}, BudgetNanos: 1000000000}
			options := connectorExecutionOptions(request)
			if options.Permission != tc.mode {
				t.Fatal("known effective permission lost")
			}
			data, err := task.MarshalCanonical(options)
			must(t, err)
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
