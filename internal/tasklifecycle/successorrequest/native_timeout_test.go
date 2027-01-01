package successorrequest

import (
	"testing"

	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
)

// A person cannot clear a native timeout on a continuation, so an inherited one
// must not keep the conversation from becoming interactive.
func TestContinuationKeepsNativeTimeoutOnlyForOrdinaryTurns(t *testing.T) {
	for name, test := range map[string]struct {
		override, omitted bool
		budget, want      string
	}{
		"inherited ordinary":        {false, true, "10m", "1m"},
		"ordinary, shorter budget":  {false, false, "30s", "30s"},
		"interactive":               {true, false, "10m", ""},
		"interactive, short budget": {true, false, "30s", ""},
	} {
		saved := taskrequest.TaskConfig{NativeTimeout: "1m", Budget: "5m"}
		got := ContinuationConfig(saved, taskrequest.TaskConfig{Interactive: test.override, Budget: test.budget}, test.omitted)
		if got.NativeTimeout != test.want || got.Interactive != test.override {
			t.Errorf("%s: native timeout %q, interactive %t", name, got.NativeTimeout, got.Interactive)
		}
	}
}
