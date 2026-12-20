package restartcustody_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/restartcustody"

	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/waitcustody"
)

func TestRuntimeRestartCustodyDecisionRefusesOnlyExactUnavailable(t *testing.T) {
	from := infrarestart.RuntimeRestartReference{RootID: strings.Repeat("c", 32), Startup: infrastartup.StartupReference{Sequence: 2, Epoch: strings.Repeat("a", 32), IntentSHA256: strings.Repeat("b", 64)}}
	foreign := from
	foreign.Startup.Sequence = 3
	observedAt := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	observe := func(reference infrarestart.RuntimeRestartReference, custody infrarestart.RuntimeRestartCustody) infrarestart.RuntimeRestartPreflight {
		// Protocol 1 is the published runtime-restart wire version.
		return infrarestart.RuntimeRestartPreflight{Protocol: 1, From: reference, Custody: custody, ObservedAt: observedAt}
	}
	for _, custody := range []infrarestart.RuntimeRestartCustody{infrarestart.RuntimeRestartCustodyAvailable, infrarestart.RuntimeRestartCustodyUnknown} {
		if err := restartcustody.Require(observe(from, custody), from); err != nil {
			t.Errorf("%s custody refused a fresh restart: %v", custody, err)
		}
	}
	err := restartcustody.Require(observe(from, infrarestart.RuntimeRestartCustodyUnavailable), from)
	var refusal *restartstate.PrivateRuntimeRestartError
	if !errors.As(err, &refusal) || refusal.ReasonCode != string(infrapreparation.PreparationReasonRuntimeRestartCustodyUnavailable) || !errors.Is(err, waitcustody.ErrDaemonWaitCustody) || errors.Is(err, restartstate.ErrPrivateRuntimeRestartPending) {
		t.Fatalf("unavailable custody was not the typed refusal: %v", err)
	}
	if err = restartcustody.Require(observe(foreign, infrarestart.RuntimeRestartCustodyUnavailable), from); !errors.Is(err, infraorigin.ErrIdentity) || errors.As(err, &refusal) {
		t.Fatalf("foreign startup observation became a custody decision: %v", err)
	}
	undated := observe(from, infrarestart.RuntimeRestartCustodyUnavailable)
	undated.ObservedAt = "not-a-time"
	legacy := observe(from, infrarestart.RuntimeRestartCustodyUnavailable)
	legacy.Protocol = 0
	for _, invalid := range []infrarestart.RuntimeRestartPreflight{undated, legacy} {
		if err = restartcustody.Require(invalid, from); err == nil || errors.As(err, &refusal) {
			t.Fatalf("invalid observation became a custody decision: %+v %v", invalid, err)
		}
	}
}
