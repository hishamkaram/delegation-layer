package runtime

import (
	"slices"
	"testing"

	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxprofile "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/profilefixture"
	"github.com/hishamkaram/delegation-layer/internal/task/reviewtarget"
)

func TestRuntimeRequirementsOmitRemovedCodexControls(t *testing.T) {
	requirements := RuntimeRequirements()
	for _, removed := range []string{"--ignore-user-config", "--ignore-rules", "--strict-config"} {
		if slices.Contains(requirements.RequiredFlags, removed) {
			t.Fatalf("runtime requirements retain removed flag %q", removed)
		}
	}
}

func TestReviewRuntimeRequirementsMatchReviewHelpSurface(t *testing.T) {
	request := cxprofile.Request()
	request.Provider = cxcontract.ReviewProvider
	request.RequestedConfig.ReviewTarget = &reviewtarget.ReviewTarget{Kind: reviewtarget.ReviewTargetUncommitted}
	requirements := ReviewRuntimeRequirementsForRequest(request)
	for _, required := range []string{"-c", "--json", "--ephemeral", "--uncommitted"} {
		if !slices.Contains(requirements.RequiredFlags, required) {
			t.Fatalf("review requirements omit %q: %q", required, requirements.RequiredFlags)
		}
	}
	for _, removed := range []string{"--sandbox", "--cd", "--color", "--output-last-message"} {
		if slices.Contains(requirements.RequiredFlags, removed) {
			t.Fatalf("review requirements retain unsupported %q: %q", removed, requirements.RequiredFlags)
		}
	}
}

func TestRuntimeRequirementsAddRequestedModelOnly(t *testing.T) {
	base := RuntimeRequirementsForRequest(cxprofile.Request(), RuntimeRequirements())
	if slices.Contains(base.RequiredFlags, "--model") {
		t.Fatalf("default runtime requirements contain model flag: %q", base.RequiredFlags)
	}
	request := cxprofile.Request()
	request.RequestedConfig.Model = "gpt-5.6"
	request.RequestedConfig.Effort = "high"
	got := RuntimeRequirementsForRequest(request, RuntimeRequirements())
	if !slices.Contains(got.RequiredFlags, "--model") || slices.Contains(got.RequiredFlags, "--effort") {
		t.Fatalf("requested Codex runtime requirements=%q", got.RequiredFlags)
	}
}

func TestLegacyRuntimeRequirementsPreserveSnapshotFlagOrder(t *testing.T) {
	requirements := LegacyRuntimeRequirements()
	want := []string{
		"-c", "--strict-config", "--sandbox", "--cd", "--ignore-user-config", "--ignore-rules",
		"--output-last-message", "--json", "--color",
	}
	if !slices.Equal(requirements.HelpArgs, []string{"exec"}) || !slices.Equal(requirements.RequiredFlags, want) {
		t.Fatalf("legacy runtime requirements=%+v", requirements)
	}
}
