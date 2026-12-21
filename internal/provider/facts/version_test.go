package facts

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/launchstamp"
)

func TestEncodeInspectionFactsAcceptsLargeRuntimeVersion(t *testing.T) {
	facts := RuntimeFacts{
		Executable: "/usr/bin/provider",
		Version:    strings.Repeat("v", 8<<10),
		SHA256:     strings.Repeat("a", 64),
	}
	if _, err := EncodeInspectionFacts(facts, nil); err != nil {
		t.Fatalf("large runtime version was rejected: %v", err)
	}
}

func TestEncodeInspectionFactsRejectsUnrecordableRuntimeVersion(t *testing.T) {
	facts := RuntimeFacts{
		Executable: "/usr/bin/provider",
		Version:    strings.Repeat("v", launchstamp.MaxProviderRuntimeEvidenceVersionBytes+1),
		SHA256:     strings.Repeat("a", 64),
	}
	if _, err := EncodeInspectionFacts(facts, nil); err == nil {
		t.Fatal("runtime version exceeding durable evidence bound was accepted")
	}
}
