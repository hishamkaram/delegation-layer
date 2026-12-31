package arguments

import (
	"errors"
	"slices"
	"strings"
	"testing"

	agyapproval "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/approval"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	agyfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/testsupport"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func interactive() taskspec.TaskRecord {
	request := agyfixture.Request()
	request.RequestedConfig.Interactive = true
	return request
}

// The bypass follows the approval exactly as in print mode, and the options that
// agy acp has no flags for never reach the command line.
func TestInteractiveArguments(t *testing.T) {
	request := interactive()
	request.RequestedConfig.Model, request.RequestedConfig.Effort = "gemini-4-neon", "low"
	request.PriorSession = &taskspec.PriorSession{Provider: agycontract.Provider, ConversationID: agyfixture.Conversation}
	base := []string{"acp", "--sandbox", "--add-dir", request.CanonicalCwd}
	for approval, want := range map[string][]string{
		agyapproval.Unattended: append(slices.Clone(base), "--dangerously-skip-permissions"),
		"accept-edits":         base,
		"plan":                 base,
	} {
		if got, err := ForCandidate(request, true, approval); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s arguments = %q, %v", approval, got, err)
		}
	}
}

func TestInteractiveArgumentsRefuseWhatACPCannotKeep(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*taskspec.TaskRecord)
		native bool
		say    string
	}{
		"native timeout":     {func(r *taskspec.TaskRecord) { r.RequestedConfig.NativeTimeout = "3s" }, true, "--native-timeout"},
		"historical profile": {func(*taskspec.TaskRecord) {}, false, "cannot continue as an interactive task"},
		"invalid conversation": {func(r *taskspec.TaskRecord) {
			r.PriorSession = &taskspec.PriorSession{Provider: agycontract.Provider, ConversationID: "--last"}
		}, true, "continuation identity"},
		"relative workspace":   {func(r *taskspec.TaskRecord) { r.CanonicalCwd = "relative" }, true, "workspace"},
		"model with a newline": {func(r *taskspec.TaskRecord) { r.RequestedConfig.Model = "a\nb" }, true, "model"},
	} {
		t.Run(name, func(t *testing.T) {
			request := interactive()
			test.change(&request)
			arguments, err := ForCandidate(request, test.native, agyapproval.Unattended)
			if !errors.Is(err, agycontract.ErrUnsupportedProfile) || arguments != nil || !strings.Contains(err.Error(), test.say) {
				t.Fatalf("arguments %q, error %v", arguments, err)
			}
		})
	}
}
