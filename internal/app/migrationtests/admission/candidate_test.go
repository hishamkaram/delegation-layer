package admission

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	admissionbinding "github.com/hishamkaram/delegation-layer/internal/admission/supervisorbinding"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func TestSupervisorOptionsForCandidateKeepOrdinaryTimeout(t *testing.T) {
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	executable, err := filepath.EvalSymlinks("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	candidate := providercandidate.ProfileCandidate{Inspection: &providerinspection.InspectionDefinition{
		Revision: providercontract.RuntimeInspectionRevision, Executable: executable,
		Arguments: []string{"--version"}, Directory: workspace,
		Environment: []string{}, OutputLimit: providerinspection.MaxInspectionOutput,
		Project: func([]byte) (json.RawMessage, error) { return json.RawMessage(`{}`), nil },
	}}
	options, err := admissionbinding.SupervisorOptionsForCandidate(pueue.Options{ObservationTimeout: time.Millisecond}, candidate)
	if err != nil {
		t.Fatal(err)
	}
	if options.ObservationTimeout != time.Millisecond {
		t.Fatalf("ordinary observation timeout=%s, want %s", options.ObservationTimeout, time.Millisecond)
	}
	longer, err := admissionbinding.SupervisorOptionsForCandidate(pueue.Options{ObservationTimeout: time.Minute}, candidate)
	if err != nil {
		t.Fatal(err)
	}
	if longer.ObservationTimeout != time.Minute {
		t.Fatalf("explicit longer observation timeout=%s was reduced", longer.ObservationTimeout)
	}
	if _, err = admissionbinding.SupervisorOptionsForCandidate(pueue.Options{ObservationTimeout: -time.Second}, candidate); !errors.Is(err, queueprotocol.ErrConfiguration) {
		t.Fatalf("negative observation timeout was accepted: %v", err)
	}
}
