package launch_test

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/launchfixture"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
)

func TestContextManifestValidatesArithmeticAndHead(t *testing.T) {
	record := launchfixture.LaunchContextFixture(t)
	manifest, _, err := infralaunch.EncodeLaunchContext(record)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"negative-control", "negative-maintenance", "overflow", "missing-head", "bad-head", "empty-with-head"} {
		changed := manifest
		switch kind {
		case "negative-control":
			changed.ControlBytes = -1
		case "negative-maintenance":
			changed.MaintenanceBytes = -1
		case "overflow":
			changed.ControlBytes = 1
			changed.MaintenanceBytes = 1<<63 - 1
		case "missing-head":
			changed.Head = ""
		case "bad-head":
			changed.Head = "bad"
		case "empty-with-head":
			changed.ControlBytes = 0
			changed.MaintenanceBytes = 0
		}
		if validateErr := changed.Validate(); !errors.Is(validateErr, infraorigin.ErrIdentity) {
			t.Fatalf("invalid %s manifest accepted: %v", kind, validateErr)
		}
	}
	maximum := int(^uint(0) >> 1)
	expected := maximum / infralaunch.ContextChunkBytes
	if maximum%infralaunch.ContextChunkBytes != 0 {
		expected++
	}
	for _, pair := range [][2]int{{0, 0}, {1, 1}, {infralaunch.ContextChunkBytes, 1}, {infralaunch.ContextChunkBytes + 1, 2}, {maximum, expected}} {
		if infralaunch.ContextChunkCount(pair[0]) != pair[1] {
			t.Fatalf("chunk count for %d: want %d", pair[0], pair[1])
		}
	}
}
