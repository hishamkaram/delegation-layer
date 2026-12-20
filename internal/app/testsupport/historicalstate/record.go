package historicalstate

import (
	"os"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func RequireDaemonIdentity(t *testing.T, label string, got generationrecord.DaemonIdentity, want supervisorref.SupervisorRef) {
	t.Helper()
	wantIdentity := generationrecord.DaemonIdentity{
		ExecutableIdentity:   want.ExecutableIdentity,
		Executable:           want.DaemonExecutable,
		SHA256:               want.DaemonSHA256,
		ConfigPath:           want.ConfigPath,
		ConfigDigest:         want.ConfigDigest,
		ResolvedConfigSHA256: want.ResolvedConfigSHA256,
		Endpoint:             want.Endpoint,
	}
	if !reflect.DeepEqual(got, wantIdentity) {
		t.Fatalf("%s = %+v, want %+v", label, got, wantIdentity)
	}
}

func Read(t *testing.T, path string, record any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if err = controlrecord.DecodeStrict(data, record); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
}
