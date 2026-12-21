package queueobservation

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
)

func TestMatchingObservationRequiresOneExactLabelAndTarget(t *testing.T) {
	identity := protocol.Identity{RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32), SpecSHA256: strings.Repeat("c", 64), MetaSHA256: strings.Repeat("d", 64)}
	label := identity.Label()
	if observation, err := Match([]queuestatus.Job{{ID: 7, Label: &label, State: protocol.StateRunning}}, identity, testsupport.ValidBinding()); err != nil || !observation.Matched || observation.State != protocol.StateRunning {
		t.Fatalf("positive match failed: %+v %v", observation, err)
	}
	wrong := "delegate:" + strings.Repeat("a", 32) + ":" + strings.Repeat("e", 32)
	if _, err := Match([]queuestatus.Job{{ID: 7, Label: &wrong, State: protocol.StateRunning}}, identity, testsupport.ValidBinding()); !errors.Is(err, protocol.ErrUnknown) {
		t.Fatalf("wrong label was accepted: %v", err)
	}
	target := int64(8)
	if _, err := Match([]queuestatus.Job{{ID: 7, Label: &label, State: protocol.StateRunning}}, protocol.Identity{RootID: identity.RootID, TaskID: identity.TaskID, SpecSHA256: identity.SpecSHA256, MetaSHA256: identity.MetaSHA256, NumericTaskID: &target}, testsupport.ValidBinding()); !errors.Is(err, protocol.ErrUnknown) {
		t.Fatalf("wrong numeric target was accepted: %v", err)
	}
}

func TestSnapshotIdentityCopiesMutableNumericTarget(t *testing.T) {
	target := int64(7)
	snapshot := Snapshot(protocol.Identity{NumericTaskID: &target})
	target = 8
	if snapshot.NumericTaskID == nil || *snapshot.NumericTaskID != 7 {
		t.Fatalf("numeric target alias escaped snapshot: %+v", snapshot)
	}
}
