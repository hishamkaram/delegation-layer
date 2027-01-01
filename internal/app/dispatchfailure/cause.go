package dispatchfailure

import (
	"fmt"

	admissionselection "github.com/hishamkaram/delegation-layer/internal/admission/selection"
	"github.com/hishamkaram/delegation-layer/internal/config"
	providerrefusal "github.com/hishamkaram/delegation-layer/internal/provider/refusal"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootrefusal"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/targetabsence"
)

// inputRefusals name the operand a request got wrong. The failure code stays
// invalid_request; the reason and the text say what to correct.
var inputRefusals = []struct {
	cause           error
	reason, message string
}{
	{config.ErrBriefNotFound, briefNotFoundReason, "The brief file does not exist. Check the path given with --brief."},
	{config.ErrBriefNotRegular, "brief_not_regular", "The brief is not a regular file. Pass one text file with --brief, not a directory or a symbolic link."},
	{config.ErrBriefTooLarge, "brief_too_large", "The brief is larger than 8 MiB. Shorten it, or name the files that the task should read instead."},
	{config.ErrBriefEmpty, "brief_empty", "The brief is empty. Write the task's instructions in it."},
	{config.ErrInvalidCwd, cwdUnavailableReason, "Delegate cannot use the working directory: it must be an existing directory that you can open. Check the path given with --cwd."},
	{config.ErrRootWorkspaceOverlap, providerrefusal.StatePlacementRejected, "The state root and the working directory overlap, so a task could write Delegate's own records. Choose a --cwd or a --root outside the other."},
}

const (
	briefNotFoundReason  = "brief_not_found"
	cwdUnavailableReason = "cwd_unavailable"
	// noReadyProviderReason marks an automatic selection that refused every provider.
	noReadyProviderReason = "no_ready_provider"

	writableStateRootMessage = "The state root lies in, or contains, a directory that the selected provider can write, so Delegate refuses it. Choose a --root outside the provider's own directories."
	missingExecutableMessage = "The provider CLI %q is not on the PATH of this command. Install it, or add its directory to PATH, then try again."
	noReadyProviderMessage   = "No provider is ready for this request. Run delegate preflight --provider ID with the same options to see why one is refused, or select one with --provider."
)

// explainCause names a cause that its owner established, as a reason code and
// the public text with one next step. It returns nothing for any other error.
func explainCause(err error) (reason, message string) {
	if refused := rootrefusal.Of(err); refused != nil {
		return refused.ReasonCode, refused.Error()
	}
	if missing := targetabsence.Of(err); missing != nil {
		return missing.ReasonCode, missing.Error()
	}
	for _, refusal := range inputRefusals {
		if prooferr.DecisionIs(err, refusal.cause) {
			return refusal.reason, refusal.message
		}
	}
	if prooferr.DecisionIs(err, admissionselection.ErrNoReadyProvider) {
		return noReadyProviderReason, noReadyProviderMessage
	}
	if providerrefusal.StateRootOverlap(err) {
		return providerrefusal.StatePlacementRejected, writableStateRootMessage
	}
	if name, missing := providerrefusal.MissingExecutable(err); missing {
		return providerrefusal.ExecutableNotFound, fmt.Sprintf(missingExecutableMessage, name)
	}
	return "", ""
}
