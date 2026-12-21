package configfixture

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
)

func AssertRooted(t *testing.T, stateRoot string) {
	t.Helper()
	configPath := filepath.Join(stateRoot, privatepath.SupervisorDirectory, "pueue.yml")
	data := fixturefiles.Read(t, configPath)
	want := filepath.Join(stateRoot, privatepath.SupervisorDirectory, "data")
	if !strings.Contains(string(data), want) {
		t.Fatalf("private config is not rooted in state: data=%q", data)
	}
}
