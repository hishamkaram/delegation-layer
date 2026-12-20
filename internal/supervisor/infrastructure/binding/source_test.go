package binding_test

import (
	"errors"
	"strings"
	"testing"

	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/bindingfixture"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestSavedBindingSourceClosedSlots(t *testing.T) {
	t.Run("canonical budget stop slot", func(t *testing.T) {
		source, binding := bindingfixture.SavedBindingSourceFixture(t, infrabinding.SavedBindingTaskStop)
		source.RecordID = "budget"
		if err := stoprecord.ValidateStopRequestID(source.RecordID); err != nil {
			t.Fatal(err)
		}
		if err := source.ValidateBinding(binding); err != nil {
			t.Fatalf("canonical stop request ID refused: %v", err)
		}
	})
	for _, kind := range []infrabinding.SavedBindingKind{infrabinding.SavedBindingTaskMetadata, infrabinding.SavedBindingTaskSubmission, infrabinding.SavedBindingTaskStop, infrabinding.SavedBindingWorkspaceRequest} {
		t.Run(string(kind), func(t *testing.T) {
			source, binding := bindingfixture.SavedBindingSourceFixture(t, kind)
			if err := source.ValidateBinding(binding); err != nil {
				t.Fatal(err)
			}
			invalid := source
			if kind == infrabinding.SavedBindingTaskStop {
				invalid.RecordID = ""
			} else {
				invalid.RecordID = strings.Repeat("c", 32)
			}
			if err := invalid.Validate(); !errors.Is(err, infraorigin.ErrIdentity) {
				t.Fatalf("invalid slot accepted: %v", err)
			}
		})
	}
	for _, corrupt := range []func(*infrabinding.SavedBindingSource){
		func(s *infrabinding.SavedBindingSource) { s.RootID = "" },
		func(s *infrabinding.SavedBindingSource) { s.OwnerID = "../other" },
		func(s *infrabinding.SavedBindingSource) { s.BindingSHA256 = "" },
		func(s *infrabinding.SavedBindingSource) { s.Kind = "inspectionrequest" },
		func(s *infrabinding.SavedBindingSource) { s.Kind = "rootpublication" },
		func(s *infrabinding.SavedBindingSource) { s.Kind = "" },
	} {
		source, _ := bindingfixture.SavedBindingSourceFixture(t, infrabinding.SavedBindingTaskMetadata)
		corrupt(&source)
		if err := source.Validate(); !errors.Is(err, infraorigin.ErrIdentity) {
			t.Fatalf("invalid source accepted: %v", err)
		}
	}
}

func TestSavedBindingSourceBindsWholeValue(t *testing.T) {
	for _, fixture := range []struct {
		name   string
		change func(*supervisorref.SupervisorRef)
	}{
		{"client path", func(b *supervisorref.SupervisorRef) { b.ClientExecutable = "/other/client" }},
		{"daemon path", func(b *supervisorref.SupervisorRef) { b.DaemonExecutable = "/other/daemon" }},
		{"client digest", func(b *supervisorref.SupervisorRef) { b.ClientSHA256 = strings.Repeat("1", 64) }},
		{"daemon digest", func(b *supervisorref.SupervisorRef) { b.DaemonSHA256 = strings.Repeat("2", 64) }},
		{"configuration path", func(b *supervisorref.SupervisorRef) { b.ConfigPath = "/other/config.yml" }},
		{"configuration digest", func(b *supervisorref.SupervisorRef) { b.ConfigDigest = strings.Repeat("3", 64) }},
		{"resolved configuration", func(b *supervisorref.SupervisorRef) { b.ResolvedConfigSHA256 = strings.Repeat("4", 64) }},
		{"endpoint", func(b *supervisorref.SupervisorRef) { b.Endpoint = "unix:/other/socket" }},
		{"observed version", func(b *supervisorref.SupervisorRef) { b.ObservedVersion = "4.0.1" }},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			source, binding := bindingfixture.SavedBindingSourceFixture(t, infrabinding.SavedBindingTaskSubmission)
			fixture.change(&binding)
			if err := supervisorref.ValidateSupervisorRef(binding); err != nil {
				t.Fatalf("changed fixture is not independently valid: %v", err)
			}
			if err := source.ValidateBinding(binding); !errors.Is(err, infraorigin.ErrIdentity) {
				t.Fatalf("changed complete binding accepted: %v", err)
			}
		})
	}
	source, binding := bindingfixture.SavedBindingSourceFixture(t, infrabinding.SavedBindingTaskMetadata)
	binding.ConfigPath = "../untrusted"
	if _, err := infrabinding.SavedBindingDigest(binding); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("invalid binding received a digest: %v", err)
	}
	if err := source.ValidateBinding(binding); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("invalid binding accepted: %v", err)
	}
}
