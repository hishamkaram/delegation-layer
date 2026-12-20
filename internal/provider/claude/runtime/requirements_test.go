package runtime

import (
	"slices"
	"testing"

	clrequestfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/requestfixture"
)

func TestRuntimeRequirementsAddRequestedModelAndEffort(t *testing.T) {
	base := ForRequest(clrequestfixture.Request())
	if slices.Contains(base.RequiredFlags, "--model") || slices.Contains(base.RequiredFlags, "--effort") {
		t.Fatalf("default runtime requirements contain optional flags: %q", base.RequiredFlags)
	}
	request := clrequestfixture.Request()
	request.RequestedConfig.Model = "claude-sonnet-4"
	request.RequestedConfig.Effort = "max"
	got := ForRequest(request)
	if !slices.Equal(got.RequiredFlags, base.RequiredFlags) {
		t.Fatalf("optional request fields changed the stable runtime probe: base=%q got=%q", base.RequiredFlags, got.RequiredFlags)
	}
}
