package dispatchfailure_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	supervisordiag "github.com/hishamkaram/delegation-layer/internal/supervisor/diagnostic"

	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession"
)

func TestDispatchPublicErrorExplainsUnresolvedGUISessionBirth(t *testing.T) {
	err := fmt.Errorf("start supervisor: %w", fmt.Errorf("%w: %w", guisession.ErrUnresolved, context.DeadlineExceeded))
	failure := failureview.Failure{Code: "supervisor_setup_failed", ReasonCode: supervisordiag.FailureReason(err), NextAction: "stop_and_report"}
	public := dispatchfailure.PublicError(failure, err)
	if failure.ReasonCode != supervisordiag.GUISessionUnresolvedReason || public == nil ||
		!strings.Contains(public.Error(), "macOS GUI login session") || !strings.Contains(public.Error(), "supervisor status --json") {
		t.Fatalf("reason %q public %v", failure.ReasonCode, public)
	}
	if !errors.Is(public, guisession.ErrUnresolved) {
		t.Fatal("public error lost its cause")
	}
}
