package settings_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/recording"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/settings"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/testsupport/configfiles"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/testsupport/shellfixture"
)

func TestValidateHarnessConfigRejectsSymlinkedEventsDirectoryComponents(t *testing.T) {
	dir := configfiles.Directory(t)
	fixture := shellfixture.New(t, dir)

	outside := filepath.Join(dir, "outside")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	parentLink := filepath.Join(dir, "events-parent-link")
	if err := os.Symlink(outside, parentLink); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "events-target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	finalLink := filepath.Join(dir, "events-final-link")
	if err := os.Symlink(target, finalLink); err != nil {
		t.Fatal(err)
	}

	for name, eventsDirectory := range map[string]string{
		"symlinked parent":          filepath.Join(parentLink, "events"),
		"symlinked final component": finalLink,
	} {
		t.Run(name, func(t *testing.T) {
			cfg := fixture.Config
			cfg.EventsDirectory = eventsDirectory
			if err := settings.Validate(cfg); err == nil {
				t.Fatalf("accepted symlinked events directory %q", eventsDirectory)
			}
		})
	}
}

func TestValidateHarnessConfigAllowsMissingCanonicalEventsDirectoryForRecorder(t *testing.T) {
	dir := configfiles.Directory(t)
	fixture := shellfixture.New(t, dir)
	if _, err := os.Lstat(fixture.Config.EventsDirectory); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fixture events directory already exists: %v", err)
	}
	if err := settings.Validate(fixture.Config); err != nil {
		t.Fatal(err)
	}
	recorder := recording.New(fixture.Config)
	if err := recorder.Begin([]string{"delegate"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(fixture.Config.EventsDirectory)
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() {
		t.Fatalf("recorder created non-directory events root: %s", fixture.Config.EventsDirectory)
	}
}
