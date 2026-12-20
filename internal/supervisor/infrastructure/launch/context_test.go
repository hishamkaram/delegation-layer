package launch_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/launchfixture"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
)

func TestInfrastructureLaunchContextBindsExactExplicitSnapshots(t *testing.T) {
	record := launchfixture.LaunchContextFixture(t)
	digest, err := record.Digest()
	if err != nil {
		t.Fatal(err)
	}
	reference := infralaunch.LaunchContextReference{SHA256: digest}
	if err = reference.ValidateContext(record, record.Root, record.RootID); err != nil {
		t.Fatal(err)
	}
	changed := record.Clone()
	changed.ControlEnvironment[1] = "CALLBACK_CONTEXT=different"
	if err = reference.ValidateContext(changed, record.Root, record.RootID); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("changed callback context accepted: %v", err)
	}
	if !slices.Equal(record.ControlEnvironment, []string{"HOME=/selected", "CALLBACK_CONTEXT=preserved"}) {
		t.Fatal("cloning exposed the original environment")
	}
	if err = reference.ValidateContext(record, record.Root, strings.Repeat("e", 32)); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("foreign context namespace accepted: %v", err)
	}
	manifest, chunks, err := infralaunch.EncodeLaunchContext(record)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := controlrecord.MarshalCanonical(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var restoredManifest infralaunch.Manifest
	if err = controlrecord.DecodeStrict(encoded, &restoredManifest); err != nil {
		t.Fatal(err)
	}
	var payload []byte
	for _, chunk := range chunks {
		payload = append(payload, chunk.Data...)
	}
	restored, err := infralaunch.DecodeContextPayload(restoredManifest, payload)
	if err != nil {
		t.Fatal(err)
	}
	if err = reference.ValidateContext(restored, record.Root, record.RootID); err != nil || restored.MaintenanceEnvironment == nil {
		t.Fatalf("explicit empty snapshot lost in storage: %v", err)
	}
}

func TestInfrastructureLaunchContextRefusesInvalidEnvironmentWithoutValues(t *testing.T) {
	for _, environment := range [][]string{nil, {"KEY=private", "KEY=other"}, {"KEY=private\x00"}} {
		record := launchfixture.LaunchContextFixture(t)
		record.ControlEnvironment = environment
		_, err := record.Digest()
		if !errors.Is(err, infraorigin.ErrIdentity) || strings.Contains(err.Error(), "private") {
			t.Fatalf("invalid context or values exposed: %v", err)
		}
	}
}
