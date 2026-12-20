package legacyref

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestHistoricalCopyClassificationUsesExactReservedLayout(t *testing.T) {
	root, original := testsupport.LegacyRef(t)
	cases := []struct {
		name  string
		value supervisorref.SupervisorRef
	}{
		{"ordinary installation", original},
		{"different root config", original},
		{"bad directory identity", original},
		{"nested directory", original},
		{"different member", original},
		{"marked generation", original},
	}
	cases[0].value.ClientExecutable = filepath.Join(filepath.Dir(root), "installed", "pueue")
	cases[1].value.ConfigPath = filepath.Join(filepath.Dir(root), "other", ".supervisor", "pueue.yml")
	cases[2].value.ClientExecutable = filepath.Join(root, ".supervisor", "pueue-pair-invalid", "pueue")
	cases[3].value.ClientExecutable = filepath.Join(root, ".supervisor", "extra", "pueue-pair-"+strings.Repeat("a", 64), "pueue")
	cases[4].value.ClientExecutable = filepath.Join(filepath.Dir(original.ClientExecutable), "unrelated")
	cases[5].value.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if IsLegacyStateSupervisorClient(root, test.value) {
				t.Fatal("ordinary or malformed selection classified as historical copy")
			}
		})
	}
}
