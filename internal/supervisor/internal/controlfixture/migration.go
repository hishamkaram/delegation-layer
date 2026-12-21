package controlfixture

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/installationfixture"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type ControlFixtureNoStart struct{}

func (ControlFixtureNoStart) GuardDaemonStart(context.Context, string, func() error) error {
	return errors.New("fixture must not start a daemon")
}

type ControlFixtureNoWait struct{}

func (ControlFixtureNoWait) RegisterDaemonWait(string, int, <-chan struct{}) error {
	return errors.New("fixture must not register a daemon")
}

type ParentMigrationFixture struct {
	Store   *taskdir.Store
	Options pueue.Options
	Target  supervisorref.SupervisorRef
	Legacy  supervisorref.SupervisorRef
	Status  string
}

const ParentMigrationClient = `#!/bin/sh
set -eu
case "${3-}" in
  --version)
    printf '%s\n' 'pueue 4.0.4'
    ;;
  status)
    if [ "${CONTROL_FIXTURE_UNAVAILABLE-}" = 1 ]; then exit 1; fi
    /bin/cat "$CONTROL_FIXTURE_STATUS"
    ;;
  *) exit 64 ;;
esac
`

func ParentMigrationPair(t *testing.T, fixture ParentMigrationFixture, version string) supervisorref.SupervisorRef {
	t.Helper()
	client, daemon := installationfixture.InstalledPairFixture(t, ParentMigrationClient+"\n# client-"+version+"\n", "#!/bin/sh\nexit 0\n# daemon-"+version+"\n")
	bound, bindErr := pueue.Bind(t.Context(), client, supervisorroot.ConfigPath(fixture.Store.Root), fixture.Options)
	if bindErr != nil {
		t.Fatal(errors.Join(bindErr, bound.CloseAfterPending(bindErr)))
	}
	binding := bound.Binding()
	if closeErr := bound.CloseAfterPending(nil); closeErr != nil {
		t.Fatal(closeErr)
	}
	binding.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	binding.ClientSHA256, binding.DaemonSHA256 = "", ""
	binding.DaemonExecutable = daemon
	return binding
}

type ParentMigrationIdentityFixture struct {
	Executable           string                          `json:"executable"`
	SHA256               string                          `json:"sha256,omitempty"`
	ExecutableIdentity   execidentity.ExecutableIdentity `json:"executable_identity,omitempty"`
	ConfigPath           string                          `json:"config_path,omitempty"`
	ConfigDigest         string                          `json:"config_digest,omitempty"`
	ResolvedConfigSHA256 string                          `json:"resolved_config_sha256,omitempty"`
	Endpoint             string                          `json:"endpoint,omitempty"`
}

func ParentMigrationIdentity(binding supervisorref.SupervisorRef) ParentMigrationIdentityFixture {
	return ParentMigrationIdentityFixture{
		Executable: binding.DaemonExecutable, SHA256: binding.DaemonSHA256, ExecutableIdentity: binding.ExecutableIdentity,
		ConfigPath: binding.ConfigPath, ConfigDigest: binding.ConfigDigest,
		ResolvedConfigSHA256: binding.ResolvedConfigSHA256, Endpoint: binding.Endpoint,
	}
}

type ParentMigrationTreeEntry struct {
	Mode     fs.FileMode
	Modified time.Time
	Content  string
}

func ParentMigrationTree(t *testing.T, root string) map[string]ParentMigrationTreeEntry {
	t.Helper()
	entries := make(map[string]ParentMigrationTreeEntry)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		value := ParentMigrationTreeEntry{Mode: info.Mode(), Modified: info.ModTime()}
		if info.Mode().IsRegular() && info.Mode().Perm()&0o111 == 0 {
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			value.Content = string(data)
		} else if info.Mode()&os.ModeSymlink != 0 {
			value.Content, err = os.Readlink(path)
			if err != nil {
				return err
			}
		}
		entries[relative] = value
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

type ParentMigrationRecordFixture struct {
	SchemaVersion int                            `json:"schema_version"`
	Legacy        ParentMigrationIdentityFixture `json:"legacy"`
	Successor     ParentMigrationIdentityFixture `json:"successor"`
	LegacyPID     int                            `json:"legacy_pid"`
	LegacyStopped bool                           `json:"legacy_stopped"`
}
