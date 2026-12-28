package successorrequest

import (
	"testing"

	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
)

func TestOutputSilenceContinuationInheritsOverridesAndDisables(t *testing.T) {
	predecessor := taskrequest.TaskConfig{OutputSilenceTimeout: "30s", Interactive: true, Permission: "read-only"}
	for _, tc := range []struct{ value, want string }{{"", "30s"}, {"250ms", "250ms"}, {"0s", "0s"}} {
		got := ContinuationConfig(predecessor, taskrequest.TaskConfig{OutputSilenceTimeout: tc.value}, true)
		if got.OutputSilenceTimeout != tc.want || !got.Interactive || got.Permission != "read-only" {
			t.Fatalf("override %q => %+v", tc.value, got)
		}
	}
	if predecessor.OutputSilenceTimeout != "30s" {
		t.Fatal("predecessor mutated")
	}
}
