package dispatchfailure

import (
	"errors"
	"fmt"
	"io/fs"

	admissioncontinuation "github.com/hishamkaram/delegation-layer/internal/admission/continuation"
	admissionselection "github.com/hishamkaram/delegation-layer/internal/admission/selection"
	"github.com/hishamkaram/delegation-layer/internal/config"
	providerrefusal "github.com/hishamkaram/delegation-layer/internal/provider/refusal"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootrefusal"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/targetabsence"
	workspaceresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
)

// inputRefusals name the operand a request got wrong. The failure code stays
// invalid_request; the reason and the text say what to correct.
var inputRefusals = []struct {
	cause           error
	reason, message string
}{
	{config.ErrBriefNotFound, briefNotFoundReason, "The brief file does not exist. Check the path given with --brief."},
	{config.ErrBriefUnavailable, briefUnavailableReason, "The brief file cannot be reached or read. Check the path given with --brief and each folder in it."},
	{config.ErrBriefNotRegular, "brief_not_regular", "The brief is not a regular file. Pass one text file with --brief, not a directory or a symbolic link."},
	{config.ErrBriefTooLarge, "brief_too_large", "The brief is larger than 8 MiB. Shorten it, or name the files that the task should read instead."},
	{config.ErrBriefEmpty, "brief_empty", "The brief is empty. Write the task's instructions in it."},
	{config.ErrInvalidCwd, cwdUnavailableReason, "Delegate cannot use the working directory: it must be an existing directory that you can enter. Check the path given with --cwd; continue uses the directory of the earlier task."},
	{config.ErrUnsupportedProvider, "provider_unknown", "Delegate has no provider with this ID. Run delegate providers to list the valid ones, then check --provider."},
	{config.ErrRootWorkspaceOverlap, providerrefusal.StatePlacementRejected, "The state root and the working directory overlap, so a task could write Delegate's own records. Choose a --cwd or a --root outside the other."},
}

const (
	briefNotFoundReason    = "brief_not_found"
	briefUnavailableReason = "brief_unavailable"
	cwdUnavailableReason   = "cwd_unavailable"
	// noReadyProviderReason marks an automatic selection that refused every provider.
	noReadyProviderReason = "no_ready_provider"

	writableStateRootMessage = "The state root lies in, or contains, a directory that the selected provider can write, so Delegate refuses it. Choose a --root outside every directory that the provider can write."
	missingExecutableMessage = "The provider CLI %q is not on the PATH of this command. Install it, or add its directory to PATH, then try again."
	noReadyProviderMessage   = "No provider is ready for this request. Run delegate preflight --provider ID with the same options to see why one is refused, or select one with --provider."
)

// deniedOperands replace the text of an operand that the operating system keeps
// from this user. The path can exist, so the text never says that it does not.
var deniedOperands = map[string]string{
	briefUnavailableReason: "The operating system denied access to the brief file. Check its permissions, and those of each folder above it.",
	cwdUnavailableReason:   "The operating system denied access to the working directory. Check its permissions, and those of each folder above it.",
}

// explainOperand names the operand that explains the whole error.
func explainOperand(err error) (reason, message string) {
	if workspaceresult.SourceCwdUnavailable(err) {
		// The helper that copies the directory keeps its cause to itself.
		err = config.ErrInvalidCwd
	}
	if recorded := recordedProvider(err); recorded != nil {
		// The earlier task chose it, not this request.
		return "", ""
	}
	var unreachable *config.UnreachableError
	errors.As(err, &unreachable)
	for _, refusal := range inputRefusals {
		switch {
		case unreachable != nil && errors.Is(unreachable, refusal.cause) && prooferr.Explains(unreachable, err):
			if denied := deniedOperands[refusal.reason]; denied != "" && errors.Is(unreachable, fs.ErrPermission) {
				return refusal.reason, denied
			}
			return refusal.reason, refusal.message
		case prooferr.Explains(refusal.cause, err):
			return refusal.reason, refusal.message
		}
	}
	return "", ""
}

func recordedProvider(err error) *admissioncontinuation.RecordedProviderError {
	var recorded *admissioncontinuation.RecordedProviderError
	errors.As(err, &recorded)
	return recorded
}

// explainCause names a cause that its owner established, as a reason code and
// the public text with one next step. It returns nothing for any other error.
func explainCause(err error) (reason, message string) {
	if refused := rootrefusal.Of(err); refused != nil {
		return refused.ReasonCode, refused.Error()
	}
	if missing := targetabsence.Of(err); missing != nil {
		return missing.ReasonCode, missing.Error()
	}
	if reason, message = explainOperand(err); reason != "" {
		return reason, message
	}
	if recorded := recordedProvider(err); recorded != nil && prooferr.Explains(recorded, err) {
		return admissioncontinuation.RecordedProviderUnknown, recorded.Error()
	}
	if admissionselection.NoReadyProvider(err) {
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
