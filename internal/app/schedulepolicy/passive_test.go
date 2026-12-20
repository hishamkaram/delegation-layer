package schedulepolicy_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"

	schedulehealth "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/health"
	schedulequota "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/quota"
)

func TestSchedulePolicyAndHealthReadsArePassive(t *testing.T) {
	root, _, _ := schedulefixture.New(t)
	initial, code, _ := schedulefixture.Run(t, app.Run, root, "policy", "get", schedulefixture.ID)
	if code != 0 || !reflect.DeepEqual(initial.SchedulePolicy, &schedulequota.QuotaPolicy{MaxHold: 6 * time.Hour}) {
		t.Fatalf("unsafe default policy %+v code=%d", initial, code)
	}
	changed, code, _ := schedulefixture.Run(t, app.Run, root, "policy", "set", schedulefixture.ID, "--quota-hold", "on", "--quota-max-hold", "2m")
	if code != 0 || !reflect.DeepEqual(changed.SchedulePolicy, &schedulequota.QuotaPolicy{Enabled: true, MaxHold: 2 * time.Minute, Revision: 1}) {
		t.Fatalf("policy not persisted %+v code=%d", changed, code)
	}
	before := schedulefixture.Snapshot(t, root)
	health, code, _ := schedulefixture.Run(t, app.Run, root, "health", schedulefixture.ID)
	if code != 0 || !reflect.DeepEqual(health.ScheduleHealth, &schedulehealth.Health{ScheduleID: schedulefixture.ID, Complete: true}) {
		t.Fatalf("invalid empty health %+v code=%d", health, code)
	}
	_, code, _ = schedulefixture.Run(t, app.Run, root, "policy", "get", schedulefixture.ID)
	if code != 0 || !reflect.DeepEqual(before, schedulefixture.Snapshot(t, root)) {
		t.Fatal("passive health/policy query mutated state")
	}
}
