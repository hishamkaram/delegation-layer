package spec_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/internal/specfixture"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
)

func TestWorkspaceBindingIsOptionalAndPartOfRequestIdentity(t *testing.T) {
	ordinary := specfixture.New(t)
	data, err := controlrecord.MarshalCanonical(ordinary)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(`"workspace"`)) {
		t.Fatal("ordinary request encoding changed")
	}
	managed := ordinary
	managed.Workspace = &taskworkspace.WorkspaceBinding{ID: strings.Repeat("3", 32), Reservation: 1, RequestSHA256: taskdigest.ComputeSHA256([]byte("admission")), BudgetNanos: 1}
	if err = taskspec.ValidateTaskRecord(&managed); err != nil {
		t.Fatal(err)
	}
	if taskspec.CompareRequests(&ordinary, &managed) {
		t.Fatal("workspace use was ignored in request equality")
	}
	other := managed
	changed := *managed.Workspace
	changed.Reservation++
	other.Workspace = &changed
	if taskspec.CompareRequests(&managed, &other) {
		t.Fatal("different workspace uses compare equal")
	}
}

func TestWorkspaceBindingRejectsInvalidUse(t *testing.T) {
	for _, binding := range []taskworkspace.WorkspaceBinding{
		{ID: "invalid", Reservation: 1, RequestSHA256: taskdigest.ComputeSHA256(nil)},
		{ID: strings.Repeat("3", 32), RequestSHA256: taskdigest.ComputeSHA256(nil)},
		{ID: strings.Repeat("3", 32), Reservation: 1, RequestSHA256: "invalid"},
	} {
		request := specfixture.New(t)
		request.Workspace = &binding
		if err := taskspec.ValidateTaskRecord(&request); err == nil {
			t.Fatalf("accepted invalid workspace binding: %+v", binding)
		}
	}
}
