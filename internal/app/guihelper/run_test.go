package guihelper

import (
	"context"
	"errors"
	"fmt"
	"testing"

	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
)

func TestGUISessionHelperFailureReasonClassifiesHelperBoundary(t *testing.T) {
	unreadable := fmt.Errorf("%w: %w", infrastructure.ErrForwardedStateUnreadable, errors.New("permission denied"))
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"unreadable target":          {unreadable, string(infrapreparation.PreparationReasonStateUnreadable)},
		"deadline while reading":     {fmt.Errorf("%w: %w", infrastructure.ErrForwardedStateUnreadable, context.DeadlineExceeded), "observation_failed"},
		"unclassified establishment": {errors.New("owner exited"), ""},
	} {
		if got := failureReason(tc.err); got != tc.want {
			t.Errorf("%s: reason %q, want %q", name, got, tc.want)
		}
	}
}
