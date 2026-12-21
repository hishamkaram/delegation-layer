package plan

import (
	"testing"

	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
)

func TestProcessGroupPlanIsDeterministicAndOwnerScoped(t *testing.T) {
	first := ProcessGroup("root", "task", "task-id")
	second := ProcessGroup("root", "task", "task-id")
	inspection := ProcessGroup("root", "inspection", "task-id")
	if first != second {
		t.Fatal("same durable identity produced different plans")
	}
	if first == inspection {
		t.Fatal("task and inspection plans share a namespace")
	}
	if err := Validate(first); err != nil {
		t.Fatalf("validate process-group plan: %v", err)
	}
}

func TestNewPlanRejectsInvalidShape(t *testing.T) {
	tests := []Plan{
		{},
		{kind: lifetimebackend.KindCgroupV2, assurance: lifetimebackend.AssuranceCooperative, identifier: "bad"},
		{kind: lifetimebackend.KindProcessGroup, assurance: lifetimebackend.AssuranceExact, identifier: "pg:00000000000000000000000000000000"},
		{kind: lifetimebackend.KindProcessGroup, assurance: lifetimebackend.AssuranceCooperative, identifier: "bad"},
	}
	for _, test := range tests {
		if _, err := NewPlan(test.kind, test.assurance, test.identifier); err == nil {
			t.Fatalf("NewPlan accepted %#v", test)
		}
	}
}
