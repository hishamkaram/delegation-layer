package scheduling

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/schedulingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/generationfixture"
	scheduletoken "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling/internal/receipt"
	fixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestSchedulingReceiptDistinguishesInstalledAndLegacyIdentity(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*supervisorref.SupervisorRef)
		valid  bool
	}{
		{"installed without executable digests", func(ref *supervisorref.SupervisorRef) {}, true},
		{"installed with client digest", func(ref *supervisorref.SupervisorRef) { ref.ClientSHA256 = strings.Repeat("a", 64) }, false},
		{"installed with daemon digest", func(ref *supervisorref.SupervisorRef) { ref.DaemonSHA256 = strings.Repeat("b", 64) }, false},
		{"installed without daemon path", func(ref *supervisorref.SupervisorRef) { ref.DaemonExecutable = "" }, false},
		{"installed with relative daemon path", func(ref *supervisorref.SupervisorRef) { ref.DaemonExecutable = "pueued" }, false},
		{"unknown identity", func(ref *supervisorref.SupervisorRef) { ref.ExecutableIdentity = "unknown" }, false},
		{"legacy complete", legacySchedulingReceiptBinding, true},
		{"legacy without daemon digest", func(ref *supervisorref.SupervisorRef) { legacySchedulingReceiptBinding(ref); ref.DaemonSHA256 = "" }, false},
		{"legacy malformed daemon digest", func(ref *supervisorref.SupervisorRef) {
			legacySchedulingReceiptBinding(ref)
			ref.DaemonSHA256 = "invalid"
		}, false},
		{"legacy without client digest", func(ref *supervisorref.SupervisorRef) { legacySchedulingReceiptBinding(ref); ref.ClientSHA256 = "" }, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			testSchedulingReceiptIdentity(t, test.mutate, test.valid)
		})
	}
}

func testSchedulingReceiptIdentity(t *testing.T, mutate func(*supervisorref.SupervisorRef), valid bool) {
	t.Helper()
	store := generationfixture.NewGenerationStore(t)
	if err := os.Mkdir(filepath.Dir(supervisorroot.ConfigPath(store.Root)), 0o700); err != nil {
		t.Fatal(err)
	}
	binding := fixturegeneration.GenerationBinding(store.Root, "identity")
	binding.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	binding.ClientSHA256, binding.DaemonSHA256 = "", ""
	mutate(&binding)
	capability := pueue.StagedLaunchCapability{AddStashed: true, EnqueueByID: true}
	err := scheduletoken.Publish(store.Root, binding, capability)
	if (err == nil) != valid {
		t.Fatalf("receipt publication valid=%t: %v", valid, err)
	}
	if !valid {
		_, present, readErr := schedulingrecord.Read(store.Root)
		if readErr != nil || present {
			t.Fatalf("invalid identity published scheduling authority: present=%t err=%v", present, readErr)
		}
		return
	}
	authorization, recorded, readErr := scheduletoken.Read(store.Root, binding)
	if readErr != nil || !recorded || authorization.StagedLaunchCapability == nil || *authorization.StagedLaunchCapability != capability {
		t.Fatalf("exact generation receipt lost authority: recorded=%t authorization=%+v err=%v", recorded, authorization, readErr)
	}
}

// Frozen legacy fields are record data; no executable is opened or hashed.
func legacySchedulingReceiptBinding(ref *supervisorref.SupervisorRef) {
	ref.ExecutableIdentity = ""
	ref.ClientSHA256, ref.DaemonSHA256 = strings.Repeat("a", 64), strings.Repeat("b", 64)
}
