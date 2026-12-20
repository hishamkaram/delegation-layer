package profile

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/settings"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/testsupport/configfiles"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/testsupport/shellfixture"
)

func TestPrepareProfileReadsAndBindsFixtureConfigDigests(t *testing.T) {
	dir := configfiles.Directory(t)
	fixture := shellfixture.New(t, dir)
	configPath := filepath.Join(dir, settings.FileName)
	configfiles.Write(t, configPath, fixture.Raw)
	source := Source(configPath)
	request := taskspec.TaskRecord{TaskID: fixture.Provider.TaskID, Provider: fakeprovider.Provider, Mode: fakeprovider.Mode, CanonicalCwd: dir}
	profile, err := source.Prepare(request)
	if err != nil {
		t.Fatal(err)
	}
	if err = profile.Validate(request); err != nil {
		t.Fatal(err)
	}
	if profile.Plan.Executable != fixture.Config.ProviderExecutable || profile.Plan.Directory != dir || profile.ObservedVersion != fixtureObservedVersion {
		t.Fatalf("profile plan=%+v version=%q", profile.Plan, profile.ObservedVersion)
	}
	wantArgs := append([]string{fixture.Config.ProviderConfig}, fixture.Provider.Argv...)
	if !slices.Equal(profile.Plan.Arguments, wantArgs) {
		t.Fatalf("provider argv=%q want=%q", profile.Plan.Arguments, wantArgs)
	}
	if profile.Effective.Digest != taskdigest.ComputeSHA256(fixture.Raw) {
		t.Fatalf("effective digest=%q", profile.Effective.Digest)
	}
	if profile.Effective.Containment != "finite-fixture-process" || profile.Effective.Approval != "fixture-no-tools" {
		t.Fatalf("effective=%+v", profile.Effective)
	}
	fixture.Config.Environment = []string{}
	fixture.Raw, err = controlrecord.MarshalCanonical(fixture.Config)
	if err != nil {
		t.Fatal(err)
	}
	configfiles.Write(t, configPath, fixture.Raw)
	profile, err = source.Prepare(request)
	if err != nil {
		t.Fatal(err)
	}
	if profile.Plan.Environment == nil {
		t.Fatal("empty explicit environment became ambient environment")
	}

	request.RequestedConfig.Model = "forbidden-model"
	if _, err = source.Prepare(request); err == nil {
		t.Fatal("model accepted by fixture profile")
	}
	request.RequestedConfig.Model = ""
	request.TaskID = "ffffffffffffffffffffffffffffffff"
	if _, err = source.Prepare(request); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("provider task mismatch=%v", err)
	}
}

func TestPrepareProfileRejectsNativeTimeoutBeforeReadingConfig(t *testing.T) {
	source := Source(filepath.Join(t.TempDir(), "missing-config.json"))
	request := taskspec.TaskRecord{
		Provider:        fakeprovider.Provider,
		Mode:            fakeprovider.Mode,
		RequestedConfig: taskrequest.TaskConfig{Permission: fakeprovider.Mode, NativeTimeout: "1s"},
	}
	if _, err := source.Prepare(request); err == nil || !strings.Contains(err.Error(), "native timeout") {
		t.Fatalf("native timeout was not rejected before config access: %v", err)
	}
}
