package pueue

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/inspectionpermit"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

type inspectionQueueTestPermit struct {
	inspectionTestPermit
	group string
}

func (p *inspectionQueueTestPermit) InspectionQueueGroup() string { return p.group }

func TestConcurrentInspectionRequiresSavedPrivateQueueAuthority(t *testing.T) {
	_, client := supervisorLeaseTestBind(t)
	identity := protocol.InspectionIdentity{RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32), QueueGroup: "default"}
	legacy := identity
	legacy.QueueGroup = ""
	if identity.Label() != legacy.Label() {
		t.Fatal("scheduling changed the immutable inspection label")
	}
	permit := &inspectionQueueTestPermit{
		inspectionTestPermit: inspectionTestPermit{
			submissionRoot: identity.RootID, submissionTask: identity.TaskID, submissionSupervisor: client.Binding(),
		},
		group: "default",
	}
	if err := inspectionpermit.ValidateSubmission(permit, identity, client.Binding()); err != nil {
		t.Fatalf("saved private default queue rejected: %v", err)
	}
	if err := inspectionpermit.ValidateSubmission(&permit.inspectionTestPermit, identity, client.Binding()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("legacy permit authorized a different queue: %v", err)
	}
	if err := inspectionpermit.ValidateSubmission(permit, legacy, client.Binding()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("default queue permit authorized legacy queue: %v", err)
	}
	if err := queueobservation.ValidateQueueBinding(identity, testsupport.ValidBinding()); !errors.Is(err, protocol.ErrConfiguration) {
		t.Fatalf("external supervisor accepted private scheduling: %v", err)
	}
	identity.QueueGroup = "unrelated"
	if err := queueobservation.ValidateInspection(identity); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("arbitrary inspection queue accepted: %v", err)
	}
}

func TestConcurrentInspectionObservationRequiresUnlimitedExactQueue(t *testing.T) {
	_, client := supervisorLeaseTestBind(t)
	identity := protocol.InspectionIdentity{RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32), QueueGroup: "default"}
	label := identity.Label()
	job := queuestatus.Job{ID: 7, Label: &label, State: protocol.StateRunning, Group: "default"}
	for _, tc := range []struct {
		name      string
		group     queuestatus.Group
		jobs      []queuestatus.Job
		wantMatch bool
	}{
		{name: "independent running worker", group: queuestatus.Group{Status: "Running", ParallelTasks: 0}, jobs: []queuestatus.Job{job}, wantMatch: true},
		{name: "paused queue", group: queuestatus.Group{Status: "Paused", ParallelTasks: 0}, jobs: []queuestatus.Job{job}},
		{name: "serialized queue", group: queuestatus.Group{Status: "Running", ParallelTasks: 1}, jobs: []queuestatus.Job{job}},
		{name: "duplicate label", group: queuestatus.Group{Status: "Running", ParallelTasks: 0}, jobs: []queuestatus.Job{job, job}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observation, err := queueobservation.MatchInspection(queuestatus.QueueSnapshot{Jobs: tc.jobs, Groups: map[string]queuestatus.Group{"default": tc.group}}, identity, client.Binding())
			if observation.Matched != tc.wantMatch || (err == nil) != tc.wantMatch {
				t.Fatalf("match=%t err=%v, want match=%t", observation.Matched, err, tc.wantMatch)
			}
		})
	}
}
