package guifailure_test

import (
	"context"
	"errors"
	"testing"

	gatewayfailure "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/failure"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"
)

func TestGUIUpgradeUncertaintyRetainsIndependentHardFaults(t *testing.T) {
	for _, test := range []struct {
		name  string
		cause error
		want  int
	}{
		{"unknown", guiupgrade.ErrUnknown, 3},
		{"observation canceled", errors.Join(guiupgrade.ErrUnknown, context.Canceled), 3},
		{"observation expired", errors.Join(guiupgrade.ErrUnknown, context.DeadlineExceeded), 3},
		{"manager fault", errors.Join(guiupgrade.ErrUnknown, servicefault.ErrManager), 1},
		{"record fault", errors.Join(guiupgrade.ErrUnknown, guiupgrade.ErrRecord), 1},
		{"write fault", errors.Join(guiupgrade.ErrUnknown, errors.New("record write failed")), 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, _, code := gatewayfailure.Project(test.cause)
			if code != test.want {
				t.Fatalf("mixed hard fault became pending: code=%d want=%d", code, test.want)
			}
			if !errors.Is(test.cause, guiupgrade.ErrUnknown) {
				t.Fatal("uncertainty cause was discarded")
			}
		})
	}
}
