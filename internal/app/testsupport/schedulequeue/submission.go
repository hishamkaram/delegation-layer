package schedulequeue

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	supervisorfixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	taskqueueidentity "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueidentity"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// This finite supervisor fixture can only report version and an empty queue.
// Production Status therefore encounters a genuinely missing numeric row;
// there is no daemon, Add, enqueue, worker or provider behind the fixture.
func Submitted(t *testing.T) (*taskdir.Store, *taskdir.TaskDir) {
	t.Helper()
	store, template, original := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, template) })
	base := supervisorfixturepaths.CanonicalTempDir(t)
	executable, configPath := filepath.Join(base, "pueue"), filepath.Join(base, "pueue.json")
	supervisorfixtureexecutable.WriteExecutable(t, executable, `#!/bin/sh
set -eu
case "${3-}" in
  --version) printf '%s\n' 'pueue 4.0.4' ;;
  status) printf '%s\n' '{"tasks":{},"groups":{}}' ;;
  *) exit 64 ;;
esac
`)
	shared := map[string]string{}
	for _, name := range []string{"pueue_directory", "runtime_directory", "unix_socket_path", "alias_file", "pid_path", "shared_secret_path", "daemon_cert", "daemon_key"} {
		shared[name] = filepath.Join(base, name)
	}
	data, err := json.Marshal(struct {
		Shared map[string]string `json:"shared"`
	}{shared})
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, configPath, data)
	client, err := pueue.Bind(t.Context(), executable, configPath, pueue.Options{Environment: []string{}})
	if client != nil {
		t.Cleanup(func() {
			if closeErr := client.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		})
	}
	if err != nil {
		t.Fatal(err)
	}
	_, meta, err := template.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	req := *original
	req.TaskID = strings.Repeat("a", 32)
	meta.TaskID, meta.SupervisorConfig = req.TaskID, client.Binding()

	return store, submit(t, store, req, meta)
}

func Private(t *testing.T) (*taskdir.Store, *taskdir.TaskDir, supervisorref.SupervisorRef) {
	t.Helper()
	store, err := taskdir.InitStore(supervisorfixturepaths.CanonicalTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	template, original := lifecyclefixture.NewAppTaskInStore(t, store, strings.Repeat("c", 32), false, nil)
	t.Cleanup(func() {
		if closeErr := template.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	binding := PrivateBinding(t, store)
	_, meta, err := template.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request := *original
	request.TaskID = strings.Repeat("a", 32)
	meta.TaskID, meta.SupervisorConfig = request.TaskID, binding

	return store, submit(t, store, request, meta), binding
}

func submit(t *testing.T, store *taskdir.Store, req taskspec.TaskRecord, meta *taskmeta.MetaRecord) *taskdir.TaskDir {
	t.Helper()
	td, err := store.CreateTask(req.TaskID, &req, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	submit, err := td.PrepareSubmission(meta.SupervisorConfig)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(submit.Consume(), submit.Release()); err != nil {
		t.Fatal(err)
	}

	recordReceipt(t, td)
	return td
}

func recordReceipt(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	req, meta, spec, metaHash, err := td.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := (queueobservation.Observation{
		Matched: true, NumericTaskID: 7, Binding: meta.SupervisorConfig,
		Identity: taskqueueidentity.TaskIdentity(req, meta, spec, metaHash, nil),
	}).Receipt()
	if err != nil {
		t.Fatal(err)
	}
	if err = td.RecordSupervisorReceipt(*receipt); err != nil {
		t.Fatal(err)
	}
}
