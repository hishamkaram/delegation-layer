package failure

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"testing"

	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	ownedrefcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
)

// Each forget failure maps to the reason naming its recovery. Identity and
// executable classifications keep precedence, and a joined cancellation or
// deadline never names a specific recovery.
func TestForgetFailureReasonMapping(t *testing.T) {
	hidden := fmt.Errorf("%w: %w", ownedrefcontract.ErrRefUnreadable, ownedrefcontract.ErrHiddenOwnedRef)
	accepted := errors.Join(ownedrefcontract.ErrRefUnreadable, ownedrefcontract.ErrGitAcceptsDanglingRef)
	tests := map[string]struct {
		err  error
		want string
	}{
		"hidden owned ref":              {err: hidden, want: "workspace_ref_hidden"},
		"hidden with independent fault": {err: errors.Join(hidden, errors.New("close fault")), want: "workspace_ref_hidden"},
		"proven acceptance":             {err: accepted, want: "git_ref_absence_unprovable"},
		"acceptance with cancellation":  {err: errors.Join(accepted, context.Canceled), want: "workspace_forget_failed"},
		"acceptance with deadline":      {err: errors.Join(accepted, context.DeadlineExceeded), want: "workspace_forget_failed"},
		"hidden with cancellation":      {err: errors.Join(hidden, context.Canceled), want: "workspace_forget_failed"},
		"unreadable without verdict":    {err: ownedrefcontract.ErrRefUnreadable, want: "workspace_forget_failed"},
		"identity change":               {err: errors.Join(workspace.ErrIdentity, errors.New("common directory replaced")), want: "workspace_forget_failed"},
		"identity mismatch decision":    {err: taskfault.ErrIdentityMismatch, want: "workspace_forget_failed"},
		"missing Git executable":        {err: fmt.Errorf("resolve Git executable: %w", exec.ErrNotFound), want: "workspace_forget_failed"},
		"hidden with identity change":   {err: errors.Join(hidden, workspace.ErrIdentity), want: "workspace_forget_failed"},
		"acceptance with missing Git":   {err: errors.Join(accepted, exec.ErrNotFound), want: "workspace_forget_failed"},
		"identity with cancellation":    {err: errors.Join(workspace.ErrIdentity, context.Canceled), want: "workspace_forget_failed"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			if got := Reason(workspace.OperationForget, test.err); got != test.want {
				t.Fatalf("forget failure reason = %q, want %q", got, test.want)
			}
		})
	}
	// Every other operation kind keeps the shared identity and executable
	// classifications.
	for _, kind := range []string{workspace.OperationProvision, workspace.OperationCapture, workspace.OperationRemove, workspace.OperationCheckpoint} {
		if got := Reason(kind, errors.Join(hidden, workspace.ErrIdentity)); got != "workspace_identity_changed" {
			t.Fatalf("%s failure reason = %q, want workspace_identity_changed", kind, got)
		}
	}
	if got := Reason(workspace.OperationRemove, hidden); got != "workspace_removal_failed" {
		t.Fatalf("removal failure reason = %q, want the removal reason", got)
	}
	if got := Reason(workspace.OperationCapture, exec.ErrNotFound); got != "git_executable_unavailable" {
		t.Fatalf("capture failure reason = %q, want git_executable_unavailable", got)
	}
}
