package inspection_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	"github.com/hishamkaram/delegation-layer/internal/provider/internal/inspectionfixture"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func TestInspectionSnapshotPinsDescriptionWithoutEvaluatingCallbacks(t *testing.T) {
	definition := inspectionfixture.Definition()
	definition.Project = nil
	definition.Remote = &providerinspection.HTTPInspectionDefinition{
		URL: "https://provider.invalid/settings", Headers: map[string]string{"Accept": "application/json"},
		Authorization: func([]byte) (string, bool, error) { t.Fatal("snapshot requested a credential"); return "", false, nil },
		Project: func([]byte, int, []byte) (json.RawMessage, error) {
			t.Fatal("snapshot ran projection")
			return nil, nil
		},
	}
	snapshot, digest, err := definition.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	data, err := controlrecord.MarshalCanonical(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "Authorization") || strings.Contains(string(data), "Project") {
		t.Fatal("serialized callback implementation")
	}
	if digest != taskdigest.ComputeSHA256(data) {
		t.Fatal("digest did not bind serialized effect description")
	}
	definition.Arguments[0] = "changed"
	definition.Environment[0] = "CHANGED=yes"
	definition.Remote.Headers["Accept"] = "changed"
	definition.Remote.URL = "https://changed.invalid/settings"
	if snapshot.Arguments[0] != "fixed-argument" || snapshot.Environment[0] != "LANG=C" || snapshot.Remote.Headers["Accept"] != "application/json" || snapshot.Remote.URL != "https://provider.invalid/settings" {
		t.Fatal("effect snapshot aliases mutable factory storage")
	}
	_, changed, err := definition.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if changed == digest {
		t.Fatal("changed effect retained its digest")
	}
	definition.Project = inspectionfixture.Definition().Project
	if _, _, err = definition.Snapshot(); !errors.Is(err, providercontract.ErrProfileUnavailable) {
		t.Fatalf("ambiguous projector routing accepted: %v", err)
	}
}

func TestInspectionSnapshotRejectsUnboundEffects(t *testing.T) {
	tests := []struct {
		name   string
		change func(*providerinspection.InspectionDefinition)
	}{
		{"relative executable", func(d *providerinspection.InspectionDefinition) { d.Executable = "security" }},
		{"malformed historical hash", func(d *providerinspection.InspectionDefinition) { d.ExecutableSHA256 = "invalid" }},
		{"ambient environment", func(d *providerinspection.InspectionDefinition) { d.Environment = nil }},
		{"duplicate environment", func(d *providerinspection.InspectionDefinition) { d.Environment = []string{"LANG=C", "LANG=other"} }},
		{"invalid argument encoding", func(d *providerinspection.InspectionDefinition) { d.Arguments = []string{string([]byte{255})} }},
		{"nul argument", func(d *providerinspection.InspectionDefinition) { d.Arguments = []string{"bad\x00argument"} }},
		{"unbounded output", func(d *providerinspection.InspectionDefinition) {
			d.OutputLimit = providerinspection.MaxInspectionOutput + 1
		}},
		{"missing projector", func(d *providerinspection.InspectionDefinition) { d.Project = nil }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			d := inspectionfixture.Definition()
			test.change(d)
			if _, _, err := d.Snapshot(); !errors.Is(err, providercontract.ErrProfileUnavailable) {
				t.Fatalf("invalid effect accepted: %v", err)
			}
		})
	}
}

func TestNativeHelperSnapshotUsesInstalledSelection(t *testing.T) {
	definition := inspectionfixture.Definition()
	definition.ExecutableSHA256 = ""
	snapshot, digest, err := definition.Snapshot()
	if err != nil {
		t.Fatalf("installed helper required an executable fingerprint: %v", err)
	}
	if snapshot.Executable != definition.Executable || snapshot.ExecutableSHA256 != "" {
		t.Fatal("snapshot changed the installed helper selection")
	}
	data, err := controlrecord.MarshalCanonical(snapshot)
	if err != nil || digest != taskdigest.ComputeSHA256(data) {
		t.Fatalf("installed helper lost definition-data integrity: %v", err)
	}
}

func TestInspectionSnapshotRejectsUnsafeRemoteDescriptions(t *testing.T) {
	tests := []struct {
		name   string
		change func(*providerinspection.HTTPInspectionDefinition)
	}{
		{"plaintext", func(r *providerinspection.HTTPInspectionDefinition) { r.URL = "http://provider.invalid/settings" }},
		{"URL credentials", func(r *providerinspection.HTTPInspectionDefinition) {
			r.URL = "https://name:password@provider.invalid/settings"
		}},
		{"missing authorization callback", func(r *providerinspection.HTTPInspectionDefinition) { r.Authorization = nil }},
		{"missing projector", func(r *providerinspection.HTTPInspectionDefinition) { r.Project = nil }},
		{"fixed credentials", func(r *providerinspection.HTTPInspectionDefinition) { r.Headers["Authorization"] = "fixture-secret" }},
		{"header injection", func(r *providerinspection.HTTPInspectionDefinition) {
			r.Headers["Accept"] = "application/json\r\nInjected: true"
		}},
		{"duplicate header", func(r *providerinspection.HTTPInspectionDefinition) { r.Headers["accept"] = "text/plain" }},
		{"invalid header name", func(r *providerinspection.HTTPInspectionDefinition) { r.Headers["bad:name"] = "value" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			d := inspectionfixture.Definition()
			d.Project = nil
			d.Remote = &providerinspection.HTTPInspectionDefinition{URL: "https://provider.invalid/settings", Headers: map[string]string{"Accept": "application/json"}, Authorization: func([]byte) (string, bool, error) { return "", false, nil }, Project: func([]byte, int, []byte) (json.RawMessage, error) { return nil, nil }}
			test.change(d.Remote)
			if _, _, err := d.Snapshot(); !errors.Is(err, providercontract.ErrProfileUnavailable) {
				t.Fatalf("unsafe remote description accepted: %v", err)
			}
		})
	}
}
