package connectorrequest_test

import (
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskfiles"
)

func TestCurrentStatusOptInAndResolveRemainSeparate(t *testing.T) {
	f := connectorfixture.Open(t)
	before := taskfiles.Snapshot(t, f.Task.Dir)
	passive, code := f.Public(t, invoke, "resolve", f.Request.TaskID)
	if code != 0 || passive.TaskObservation != nil {
		t.Fatalf("passive resolve became current observation: %+v %d", passive, code)
	}
	legacy, code := f.Public(t, invoke, "status", f.Request.TaskID)
	if code != 0 || legacy.TaskObservation != nil {
		t.Fatalf("flagless status changed its public shape: %+v %d", legacy, code)
	}
	current, code := f.Public(t, invoke, "status", f.Request.TaskID, "--observe-only")
	if code != 0 || current.TaskObservation == nil || current.TaskObservation.Source != "native_current" || current.TaskObservation.Queue != nil {
		t.Fatalf("guarded current unsubmitted status failed: %+v %d", current, code)
	}
	execution := current.TaskObservation.Execution
	if execution == nil || execution.Permission != f.Request.Mode || execution.PermissionIntent != nil || execution.EffectiveConfig.Containment != "fixture-only" {
		t.Fatalf("public observation lost stored execution or invented legacy intent: %+v", execution)
	}
	if after := taskfiles.Snapshot(t, f.Task.Dir); !reflect.DeepEqual(before, after) {
		t.Fatal("current status changed task records")
	}
}
