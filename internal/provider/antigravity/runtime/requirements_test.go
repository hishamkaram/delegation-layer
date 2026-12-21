package runtime

import (
	"slices"
	"testing"

	agyfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/testsupport"
)

func TestRuntimeRequirementsAddOptionalFlagsOnlyWhenRequested(t *testing.T) {
	base := ForRequest(agyfixture.Request())
	if slices.Contains(base.RequiredFlags, "--model") || slices.Contains(base.RequiredFlags, "--effort") {
		t.Fatalf("default runtime requirements contain optional flags: %q", base.RequiredFlags)
	}
	request := agyfixture.Request()
	request.RequestedConfig.Model = "gemini-3-pro"
	request.RequestedConfig.Effort = "high"
	got := ForRequest(request)
	if !slices.Contains(got.RequiredFlags, "--model") || !slices.Contains(got.RequiredFlags, "--effort") {
		t.Fatalf("requested runtime requirements omitted optional flags: %q", got.RequiredFlags)
	}
}
