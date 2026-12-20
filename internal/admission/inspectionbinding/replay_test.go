package inspectionbinding

import (
	"strings"
	"testing"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

func TestRuntimeInspectionBindingKeepsCapabilityContractAcrossIdentityRefresh(t *testing.T) {
	base := inspectioncontract.Binding{DefinitionRevision: providercontract.RuntimeInspectionRevision, CapabilitySHA256: strings.Repeat("a", 64), Environment: []string{"LANG=C"}, EnvironmentRecorded: true}
	changed := base
	changed.CapabilitySHA256 = strings.Repeat("b", 64)
	if sameBase(base, changed) {
		t.Fatal("runtime capability contract drift was accepted")
	}
	identityRefresh := base
	identityRefresh.DefinitionSHA256 = strings.Repeat("c", 64)
	if !sameBase(base, identityRefresh) {
		t.Fatal("runtime executable identity refresh was rejected")
	}
	legacy := base
	legacy.CapabilitySHA256 = ""
	if !sameBase(base, legacy) {
		t.Fatal("legacy runtime binding was not left for a fresh capability probe")
	}
	legacyChanged := legacy
	legacyChanged.DefinitionSHA256 = strings.Repeat("d", 64)
	if sameBase(base, legacyChanged) {
		t.Fatal("markerless runtime binding relaxed executable identity")
	}
	legacyNonEmpty := base
	legacyNonEmpty.EnvironmentRecorded = false
	if !sameBase(base, legacyNonEmpty) {
		t.Fatal("legacy non-empty environment binding was not normalized as recorded")
	}
	explicitEmpty := base
	explicitEmpty.Environment = []string{}
	explicitEmpty.EnvironmentRecorded = true
	legacyEmpty := explicitEmpty
	legacyEmpty.EnvironmentRecorded = false
	if sameBase(explicitEmpty, legacyEmpty) {
		t.Fatal("inherited and explicit-empty environment bindings were treated as equivalent")
	}
	mixed := inspectioncontract.Binding{
		DefinitionRevision: providercontract.RuntimeInspectionRevision,
		DefinitionSHA256:   strings.Repeat("a", 64),
		HelperExecutable:   "/usr/bin/security",
		HelperSHA256:       strings.Repeat("c", 64),
		Environment:        []string{"LANG=C"},
	}
	mixedChanged := mixed
	mixedChanged.DefinitionSHA256 = strings.Repeat("b", 64)
	mixedChanged.HelperExecutable = "/usr/bin/other-helper"
	if sameBase(mixed, mixedChanged) {
		t.Fatal("mixed native/runtime binding relaxed its native contract")
	}
}
