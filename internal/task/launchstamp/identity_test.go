package launchstamp

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func TestProviderRuntimeIdentityAcceptsOptionalObservations(t *testing.T) {
	digest := taskdigest.ComputeSHA256([]byte("provider"))
	for _, identity := range []ProviderRuntimeIdentity{
		{},
		{Executable: "/provider"},
		{Executable: "/provider", Version: "provider-v1"},
		{Executable: "/provider", SHA256: digest},
		{Executable: "/provider", Version: "provider-v1", SHA256: digest},
	} {
		if err := ValidateProviderRuntimeIdentity(identity); err != nil {
			t.Fatalf("optional provider observation %+v rejected: %v", identity, err)
		}
		if err := ValidateProviderRuntimeEvidenceIdentity(identity); err != nil {
			t.Fatalf("optional provider evidence %+v rejected: %v", identity, err)
		}
	}
}

func TestProviderRuntimeIdentityRejectsMalformedPresentObservations(t *testing.T) {
	digest := taskdigest.ComputeSHA256([]byte("provider"))
	for _, identity := range []ProviderRuntimeIdentity{
		{Version: "provider-v1"},
		{SHA256: digest},
		{Version: "provider-v1", SHA256: digest},
		{Executable: "provider", Version: "provider-v1", SHA256: digest},
		{Executable: "/provider/../provider"},
		{Executable: "/provider", SHA256: "invalid"},
		{Executable: "/provider", SHA256: strings.ToUpper(digest)},
		{Executable: "/provider", SHA256: digest[:63]},
		{Executable: "/provider", Version: " "},
		{Executable: "/provider", Version: "provider\nversion"},
		{Executable: "/provider", Version: string([]byte{'p', 0xff, 'v'})},
	} {
		if err := ValidateProviderRuntimeIdentity(identity); err == nil {
			t.Fatalf("malformed provider observation %+v was accepted", identity)
		}
		if err := ValidateProviderRuntimeEvidenceIdentity(identity); err == nil {
			t.Fatalf("malformed provider evidence %+v was accepted", identity)
		}
	}
}

func TestProviderRuntimeIdentityVersionHasNoReleaseBound(t *testing.T) {
	identity := ProviderRuntimeIdentity{Executable: "/provider", Version: "provider-v1", SHA256: taskdigest.ComputeSHA256([]byte("provider"))}
	if err := ValidateProviderRuntimeIdentity(identity); err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"provider\nversion", "provider\x1bversion", string([]byte{'p', 0xff, 'v'})} {
		identity.Version = version
		if err := ValidateProviderRuntimeIdentity(identity); err == nil {
			t.Fatalf("invalid provider runtime version was accepted: %q", version)
		}
	}
	identity.Version = strings.Repeat("v", 8<<10)
	if err := ValidateProviderRuntimeIdentity(identity); err != nil {
		t.Fatalf("large provider runtime version was rejected: %v", err)
	}
	identity.Version = strings.Repeat("v", MaxProviderRuntimeEvidenceVersionBytes+1)
	if err := ValidateProviderRuntimeIdentity(identity); err != nil {
		t.Fatalf("runtime identity acquired an admission size bound: %v", err)
	}
	if err := ValidateProviderRuntimeEvidenceIdentity(identity); !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
		t.Fatalf("oversized terminal evidence version error=%v, want ErrControlRecordTooBig", err)
	}
}
