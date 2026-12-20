package config_test

import (
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	fixtureconfig "github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/config"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/internal/testsupport/configfixture"
)

func TestParseProviderConfigUsesProvidedBytes(t *testing.T) {
	dir := t.TempDir()
	first := configfixture.New(dir, "success")
	first.Argv = []string{"first-literal"}
	firstData, err := controlrecord.MarshalCanonical(first)
	if err != nil {
		t.Fatal(err)
	}

	second := first
	second.Argv = []string{"second-literal"}
	configPath := configfixture.Write(t, dir, second)
	parsed, err := fixtureconfig.Parse(firstData)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(parsed.Argv, first.Argv) {
		t.Fatalf("parsed supplied bytes=%q want=%q", parsed.Argv, first.Argv)
	}

	loaded, err := fixtureconfig.Load(configPath, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(loaded.Argv, second.Argv) {
		t.Fatalf("loaded file bytes=%q want=%q", loaded.Argv, second.Argv)
	}
}
