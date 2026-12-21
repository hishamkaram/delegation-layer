package provider

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

func TestProviderNamesAreTheContractTypes(t *testing.T) {
	pairs := []struct {
		name     string
		provider reflect.Type
		contract reflect.Type
	}{
		{"ContinuationMode", reflect.TypeFor[ContinuationMode](), reflect.TypeFor[contract.ContinuationMode]()},
		{"ReadOnlyMechanism", reflect.TypeFor[ReadOnlyMechanism](), reflect.TypeFor[contract.ReadOnlyMechanism]()},
		{"ReadOnlyContainment", reflect.TypeFor[ReadOnlyContainment](), reflect.TypeFor[contract.ReadOnlyContainment]()},
		{"ReadOnlyCapability", reflect.TypeFor[ReadOnlyCapability](), reflect.TypeFor[contract.ReadOnlyCapability]()},
		{"RuntimeCapability", reflect.TypeFor[RuntimeCapability](), reflect.TypeFor[contract.RuntimeCapability]()},
		{"Description", reflect.TypeFor[Description](), reflect.TypeFor[contract.Description]()},
	}
	for _, pair := range pairs {
		if pair.provider != pair.contract {
			t.Errorf("provider.%s is a distinct type from contract.%s", pair.name, pair.name)
		}
	}
	if !errors.Is(ErrProfileUnavailable, contract.ErrProfileUnavailable) {
		t.Fatal("provider.ErrProfileUnavailable is not the contract error value")
	}
}

func TestProviderConstantsKeepTheirPublishedValues(t *testing.T) {
	values := []struct{ got, want string }{
		{OptionInteractive, "interactive"},
		{OptionContinuation, "continuation"},
		{OptionEffort, "effort"},
		{OptionModel, "model"},
		{OptionNativeTimeout, "native-timeout"},
		{OptionReviewTarget, "review-target"},
		{string(ContinuationNative), "native"},
		{string(ContinuationCheckpoint), "checkpoint"},
		{string(ContinuationUnsupported), "unsupported"},
		{string(ReadOnlyNativePlan), "native-plan"},
		{string(ReadOnlyNativeSandbox), "native-sandbox"},
		{string(ReadOnlyToolAllowlist), "tool-allowlist"},
		{string(ReadOnlyProviderOwned), "provider-owned"},
		{ErrProfileUnavailable.Error(), "provider permission profile is not available"},
	}
	for _, value := range values {
		if value.got != value.want {
			t.Errorf("constant = %q, want %q", value.got, value.want)
		}
	}
}

// asContractDescription compiles only while provider.Description and
// contract.Description are one type.
func asContractDescription(description contract.Description) contract.Description {
	return description
}

func TestDescriptionBytesAreIdenticalThroughBothNames(t *testing.T) {
	viaProvider := Description{
		ID: "alpha", Continuation: ContinuationCheckpoint, SupportedOptions: []string{OptionModel},
		ReadOnly: ReadOnlyCapability{Supported: true, Mechanism: ReadOnlyToolAllowlist, Containment: ReadOnlyProviderOwned},
		Runtime:  RuntimeCapability{VersionArgs: []string{"-v"}, RequiredFlags: []string{"--json"}}, Discoverable: true,
	}
	viaContract := asContractDescription(viaProvider)
	left, err := json.Marshal(viaProvider)
	if err != nil {
		t.Fatalf("Marshal(provider.Description) error = %v", err)
	}
	right, err := json.Marshal(viaContract)
	if err != nil {
		t.Fatalf("Marshal(contract.Description) error = %v", err)
	}
	if string(left) != string(right) {
		t.Fatalf("serialized descriptions differ:\nprovider %s\ncontract %s", left, right)
	}
}
