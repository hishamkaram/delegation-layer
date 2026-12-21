package settings_test

import (
	"path/filepath"
	"testing"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/hookconfig"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/settings"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/testsupport/configfiles"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/testsupport/shellfixture"
)

func TestLoadHarnessConfigIsStrictAndBounded(t *testing.T) {
	dir := configfiles.Directory(t)
	fixture := shellfixture.New(t, dir)
	path := filepath.Join(dir, settings.FileName)
	configfiles.Write(t, path, fixture.Raw)
	loaded, err := settings.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Config.ProviderConfig != fixture.Config.ProviderConfig || taskdigest.ComputeSHA256(loaded.Raw) != taskdigest.ComputeSHA256(fixture.Raw) {
		t.Fatalf("loaded config changed: %+v", loaded)
	}

	bad := append([]byte(nil), fixture.Raw...)
	bad = append(bad[:len(bad)-2], []byte(`,"Schema_version":1}`+"\n")...)
	configfiles.Write(t, path, bad)
	if _, err = settings.Load(path); err == nil {
		t.Fatal("wrong-case config field accepted")
	}
}

func TestValidateHarnessConfigRejectsUnboundedOrMisplacedHooks(t *testing.T) {
	dir := configfiles.Directory(t)
	fixture := shellfixture.New(t, dir)
	fixture.Config.Hooks = hookconfig.HookConfig{Mode: hookconfig.HookNormal, DelayMS: 10001, ReleasePath: filepath.Join(dir, "release")}
	if err := settings.Validate(fixture.Config); err == nil {
		t.Fatal("invalid normal hook accepted")
	}

	fixture.Config.Hooks = hookconfig.HookConfig{Mode: hookconfig.HookNormal, DelayMS: 0, ReleasePath: filepath.Join(dir, "release")}
	if err := settings.Validate(fixture.Config); err != nil {
		t.Fatal(err)
	}

	fixture.Config.Hooks = hookconfig.HookConfig{Mode: hookconfig.HookStartDelayed, DelayMS: 10, ReleasePath: filepath.Join(dir, "release")}
	if err := settings.Validate(fixture.Config); err != nil {
		t.Fatal(err)
	}
	fixture.Config.Hooks.ReleasePath = dir + string(filepath.Separator) + ".." + string(filepath.Separator) + "release"
	if err := settings.Validate(fixture.Config); err == nil {
		t.Fatal("unclean release path accepted")
	}

	fixture.Config.Hooks = hookconfig.HookConfig{Mode: hookconfig.HookPublicationDelayed, DelayMS: 0, ReleasePath: filepath.Join(dir, "publication.release")}
	if err := settings.Validate(fixture.Config); err != nil {
		t.Fatal(err)
	}
	fixture.Config.Hooks.ReleasePath = ""
	if err := settings.Validate(fixture.Config); err == nil {
		t.Fatal("publication-delayed hook accepted without explicit release path")
	}
}
