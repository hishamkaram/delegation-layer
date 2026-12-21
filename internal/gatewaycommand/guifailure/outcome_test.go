package guifailure_test

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/guifailure"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"
)

func TestGUIUpgradeNotStartedPublicErrorRequiresCleanOutcome(t *testing.T) {
	for _, cause := range []error{nil, servicefault.ErrManager, guiupgrade.ErrRecord, context.Canceled, context.DeadlineExceeded} {
		err := errors.Join(&guiupgrade.NotStartedError{ExitCode: 1}, cause)
		failure, next, code, matched := guifailure.Project(err)
		if cause == nil {
			if !matched || code != 3 || failure != "gateway_upgrade_not_started" || next != "retry_gateway_upgrade_same_profile" {
				t.Fatalf("known not-started outcome lost supported retry: %s %s %d", failure, next, code)
			}
		} else if matched && code == 3 {
			t.Fatalf("mixed not-started cause became retry advice: %v", cause)
		}
	}
}
