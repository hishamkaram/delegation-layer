package launchcheck_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/tracefixture"
)

func TestLifetimeFencesPublicationAfterOwnedWait(t *testing.T) {
	td, permit, plan, _ := runfixture.Task(t, "echo")
	events := &tracefixture.Log{}
	result := execution.Run(td, permit, plan, execution.Options{
		Lifetime: lifetimefixture.Recording{Events: events},
		Hooks:    execution.Hooks{Event: events.Add},
	})
	runfixture.AssertSuccess(t, result)
	observed := events.Snapshot()
	tracefixture.Order(t, observed, "start-authorized", "lifetime-start")
	tracefixture.Order(t, observed, "lifetime-start", "started")
	tracefixture.Order(t, observed, "wait-completed", "lifetime-finish")
	tracefixture.Order(t, observed, "lifetime-finish", "lifetime-close")
	tracefixture.Order(t, observed, "lifetime-close", "sealed")
}
