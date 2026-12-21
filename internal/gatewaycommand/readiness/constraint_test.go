package readiness_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	gatewayfailure "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/failure"
	gatewayoutput "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/output"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/readiness"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestNativeReadinessRefusalPreservesConflictWithoutMaskingMixedFaults(t *testing.T) {
	for _, transition := range []nativeupgrade.NativeTransition{{Pending: true}, {HandoffNeeded: true}} {
		_, err := readiness.Constrain(true, transition, nil)
		if !errors.Is(err, task.ErrRequestConflict) {
			t.Fatal("readiness refusal lost conflict identity")
		}
		for _, extra := range []error{nil, errors.New("controlled I/O fault"), context.Canceled, task.ErrRequestConflict} {
			joined := errors.Join(err, extra)
			failure, next, code := gatewayfailure.Project(joined)
			if extra == nil {
				if failure != "gateway_native_readiness_required" || next != "inspect_same_profile" || code != 1 {
					t.Fatalf("known readiness mapping lost: %s %s %d", failure, next, code)
				}
			} else if failure == "gateway_native_readiness_required" {
				t.Fatal("readiness refusal masked mixed fault")
			}
		}
		var output, diagnostic bytes.Buffer
		if gatewayoutput.Present(gatewayreply.Response{Action: "upgrade"}, err, false, &output, &diagnostic) != 1 || !strings.Contains(diagnostic.String(), "Native readiness requires inspection") {
			t.Fatal("bounded readiness human summary missing")
		}
		fault := errors.New("controlled inspect fault")
		_, mixed := readiness.Constrain(true, transition, fault)
		if readiness.RequiredOnly(mixed) || !errors.Is(mixed, fault) {
			t.Fatal("Inspect fault relabeled as proven readiness refusal")
		}
	}
}
