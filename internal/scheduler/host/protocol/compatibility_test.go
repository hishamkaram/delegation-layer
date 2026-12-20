package protocol

import (
	"errors"
	"strings"
	"testing"
)

func TestHostCompatibilityUsesNativeProtocolWithoutExecutableDigest(t *testing.T) {
	status := Status{Protocol: ProtocolVersion, BuildID: strings.Repeat("a", 64)}
	if err := CheckCompatible(status); err != nil {
		t.Fatalf("historical build data blocked compatible protocol: %v", err)
	}
	status.Protocol++
	if err := CheckCompatible(status); !errors.Is(err, ErrIncompatible) {
		t.Fatalf("unsupported protocol accepted: %v", err)
	}
}
