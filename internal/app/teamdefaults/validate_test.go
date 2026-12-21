package teamdefaults

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

func TestTeamsDefaultsDoNotRequireTaskOptionsOrDiscoverModels(t *testing.T) {
	catalog := nativecatalog.New()
	for _, defaults := range []contract.ExecutionDefaults{
		{Provider: "ccr:print"},
		{Provider: "codex:exec", Model: "literal-unlisted-provider-alias", Effort: "max"},
	} {
		if err := Validate(catalog, defaults); err != nil {
			t.Fatalf("valid supplied defaults rejected: %+v: %v", defaults, err)
		}
	}
	for _, defaults := range []contract.ExecutionDefaults{
		{Provider: "unknown:print"}, {Provider: "fixture"},
	} {
		if err := Validate(catalog, defaults); !errors.Is(err, contract.ErrInvalidDefinition) {
			t.Fatalf("unsupported defaults did not fail explicitly: %+v: %v", defaults, err)
		}
	}
}

func TestTeamsDefaultsRejectOnlySuppliedUnsupportedCapabilities(t *testing.T) {
	registration, err := nativecatalog.New().Lookup("codex:exec")
	if err != nil {
		t.Fatal(err)
	}
	registration.Description.SupportedOptions = []string{providercontract.OptionInteractive, providercontract.OptionContinuation}
	catalog, err := commonprovider.NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	for _, defaults := range []contract.ExecutionDefaults{
		{Provider: "codex:exec"}, {Provider: "codex:exec", Effort: "default"},
	} {
		if err = Validate(catalog, defaults); err != nil {
			t.Fatalf("omitted/provider-default option rejected: %v", err)
		}
	}
	for _, defaults := range []contract.ExecutionDefaults{
		{Provider: "codex:exec", Model: "literal"}, {Provider: "codex:exec", Effort: "high"},
	} {
		if err = Validate(catalog, defaults); !errors.Is(err, contract.ErrInvalidDefinition) {
			t.Fatalf("unsupported supplied option accepted: %+v: %v", defaults, err)
		}
	}
}
