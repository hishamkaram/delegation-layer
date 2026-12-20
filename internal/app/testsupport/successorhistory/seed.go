package successorhistory

import (
	"os"
	"path/filepath"
	"testing"

	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type State struct {
	Store    *taskdir.Store
	bindings map[string]supervisorref.SupervisorRef
}

func (f State) Binding(name string) supervisorref.SupervisorRef { return f.bindings[name] }

func New(t *testing.T, store *taskdir.Store) State {
	t.Helper()
	base := filepath.Dir(supervisorroot.ConfigPath(store.Root))
	// Native binding creates these configured directories before publication.
	for _, directory := range []string{"data", "run"} {
		if mkdirErr := os.MkdirAll(filepath.Join(base, directory), 0o700); mkdirErr != nil {
			t.Fatal(mkdirErr)
		}
	}
	testfile.Write(t, filepath.Join(base, "bootstrap.lock"), nil)
	fixture := State{Store: store, bindings: make(map[string]supervisorref.SupervisorRef)}
	for _, name := range []string{"A", "B", "C"} {
		digest := taskdigest.ComputeSHA256([]byte("generation " + name))
		binding := admissioncleanupfixture.ContinuationSupervisorRef(store.Root, digest, "unix:"+filepath.Join(base, "run", name+".sock"))
		binding.ConfigDigest = taskdigest.ComputeSHA256(continuationSuccessorTestConfig(t, store.Root, name))
		// A no-head continuation must use the published records even after the
		// predecessor installation disappears. Neither executable exists.
		binding.ClientExecutable = filepath.Join(base, "removed-"+name, "pueue")
		binding.DaemonExecutable = filepath.Join(base, "removed-"+name, "pueued")
		fixture.bindings[name] = binding
	}
	return fixture
}

func Seed(t *testing.T, fixture State, edges [][2]string, published string) {
	t.Helper()
	base := filepath.Dir(supervisorroot.ConfigPath(fixture.Store.Root))
	migrations := make([]map[string]any, 0, len(edges))
	for index, edge := range edges {
		migration := continuationSuccessorTestMigration(fixture.bindings[edge[0]], fixture.bindings[edge[1]])
		migration["legacy_pid"] = 101 + index
		migrations = append(migrations, migration)
	}
	// These envelopes mirror the private package's persisted history and
	// publication records. They deliberately create no inspection group head.
	WriteRecord(t, filepath.Join(base, "migration-history.json"), map[string]any{
		"schema_version": task.SchemaVersion, "migrations": migrations,
	})
	current := fixture.bindings[published]
	WriteRecord(t, filepath.Join(base, "supervisor.identity.json"), map[string]any{
		"schema_version": task.SchemaVersion, "binding": current,
	})
	WriteRecord(t, filepath.Join(base, "daemon.identity.json"), map[string]any{
		"executable": current.DaemonExecutable, "sha256": current.DaemonSHA256,
	})
	testfile.Write(t, current.ConfigPath, continuationSuccessorTestConfig(t, fixture.Store.Root, published))
	if complete, err := generationhistory.Complete(fixture.Store.Root, current); err != nil || !complete {
		t.Fatalf("published fixture is incomplete: complete=%t err=%v", complete, err)
	}
}

func continuationSuccessorTestMigration(legacy, successor supervisorref.SupervisorRef) map[string]any {
	return map[string]any{
		"schema_version": task.SchemaVersion, "legacy_pid": 101, "legacy_stopped": true,
		"legacy": continuationSuccessorTestIdentity(legacy), "successor": continuationSuccessorTestIdentity(successor),
	}
}

func continuationSuccessorTestIdentity(binding supervisorref.SupervisorRef) map[string]any {
	return map[string]any{
		"executable": binding.DaemonExecutable, "sha256": binding.DaemonSHA256,
		"config_path": binding.ConfigPath, "config_digest": binding.ConfigDigest,
		"resolved_config_sha256": binding.ResolvedConfigSHA256, "endpoint": binding.Endpoint,
	}
}

func Block(t *testing.T, fixture State, blocker string) {
	t.Helper()
	base := filepath.Dir(supervisorroot.ConfigPath(fixture.Store.Root))
	switch blocker {
	case "migration journal":
		WriteRecord(t, filepath.Join(base, "migration.json"), continuationSuccessorTestMigration(fixture.bindings["A"], fixture.bindings["B"]))
	case "identity publication":
		WriteRecord(t, filepath.Join(base, "identity.pending.json"), map[string]any{
			"schema_version": task.SchemaVersion, "binding": fixture.bindings["B"],
		})
	case "recovery alias":
		config := continuationSuccessorTestConfig(t, fixture.Store.Root, "A")
		configPath := filepath.Join(base, "legacy-pueue.yml")
		testfile.Write(t, configPath, config)
		WriteRecord(t, filepath.Join(base, "legacy-supervisor.json"), map[string]any{
			"schema_version": task.SchemaVersion, "supervisor": fixture.bindings["A"],
			"config_path": configPath, "config_sha256": taskdigest.ComputeSHA256(config),
		})
	default:
		t.Fatalf("unknown publication blocker %q", blocker)
	}
}

func continuationSuccessorTestConfig(t *testing.T, root, name string) []byte {
	t.Helper()
	base := filepath.Dir(supervisorroot.ConfigPath(root))
	data, err := controlrecord.MarshalCanonical(map[string]any{
		"shared": map[string]any{
			"pueue_directory":         filepath.Join(base, "data"),
			"runtime_directory":       filepath.Join(base, "run"),
			"alias_file":              filepath.Join(base, "aliases.yml"),
			"use_unix_socket":         true,
			"unix_socket_path":        filepath.Join(base, "run", name+".sock"),
			"unix_socket_permissions": 448,
			"pid_path":                filepath.Join(base, "run", "pueue.pid"),
			"shared_secret_path":      filepath.Join(base, "data", "shared_secret"),
			"daemon_cert":             filepath.Join(base, "data", "certs", "daemon.cert"),
			"daemon_key":              filepath.Join(base, "data", "certs", "daemon.key"),
		},
		"daemon": map[string]any{"shell_command": []string{"/bin/sh", "-c", "{{ pueue_command_string }}"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func WriteRecord(t *testing.T, path string, record any) {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, path, data)
}
