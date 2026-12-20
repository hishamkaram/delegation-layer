package nativecatalog

import (
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestProductionCatalogDoesNotExposeHistoricalFixtureLaunch(t *testing.T) {
	catalog := New()
	if _, err := catalog.Lookup("fixture:test"); err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Prepare(taskRecordForProviderTest("fixture:test", "read-only"), os.Environ()); !errors.Is(err, providercontract.ErrProfileUnavailable) {
		t.Fatalf("fixture acquired production launch authority: %v", err)
	}
}

// TestProductionContinuationRegistrationsDeclareSuccessorPreparation guards
// the new-successor contract of every discoverable production registration
// that can launch and continue: its own PrepareSuccessor decides which
// predecessor facts carry forward, so none may silently fall back to
// reconstructing the predecessor's recorded launch. The generic catalog
// fallback remains available to other compositions.
func TestProductionContinuationRegistrationsDeclareSuccessorPreparation(t *testing.T) {
	catalog := New()
	var checked []string
	for _, description := range catalog.Descriptions() {
		registration, err := catalog.Lookup(description.ID)
		if err != nil {
			t.Fatal(err)
		}
		if registration.Prepare == nil || registration.Description.Continuation == providercontract.ContinuationUnsupported {
			continue
		}
		checked = append(checked, description.ID)
		if registration.PrepareSuccessor == nil {
			t.Errorf("%s continues without its own successor preparation", description.ID)
		}
	}
	if len(checked) == 0 {
		t.Fatal("production catalog exposes no launchable continuation registration")
	}
	if slices.Contains(checked, "codex:review") || slices.Contains(checked, config.ProviderFixture) {
		t.Fatalf("guard checked a registration without continuation launch: %v", checked)
	}
}

func taskRecordForProviderTest(id, mode string) taskspec.TaskRecord {
	return taskspec.TaskRecord{Provider: id, Mode: mode, RequestedConfig: taskrequest.TaskConfig{Permission: mode}}
}
