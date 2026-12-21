package pueue

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestNewClientRequiresInstalledSelectionForHistoricalCopy(t *testing.T) {
	root, legacy := testsupport.LegacyRef(t)
	if !legacyref.IsLegacyStateSupervisorClient(root, legacy) {
		t.Fatal("complete historical reserved layout was not recognized")
	}
	if client, err := NewClient(legacy, Options{}); !errors.Is(err, protocol.ErrBinding) || client != nil {
		t.Fatalf("historical copy gained implicit execution: client=%v err=%v", client, err)
	}
	selected := filepath.Join(filepath.Dir(root), "installed", "pueue")
	client, err := NewClient(legacy, Options{RuntimeClientExecutable: selected})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if client.Binding() != legacy {
		t.Fatal("installed transport rewrote durable legacy authority")
	}
	actual := client.RuntimeBinding()
	if actual.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 || actual.ClientExecutable != selected || actual.ClientSHA256 != "" || actual.DaemonSHA256 != "" || !supervisorref.SameSupervisorIdentity(actual, legacy) {
		t.Fatalf("installed transport lost representation or logical identity: %+v", actual)
	}
}

func TestObservationReceiptPreservesInstalledExecutableIdentity(t *testing.T) {
	_, binding := testsupport.LegacyRef(t)
	binding.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	binding.ClientSHA256, binding.DaemonSHA256 = "", ""
	observed := queueobservation.Observation{Matched: true, NumericTaskID: 7, Binding: binding, Identity: protocol.Identity{
		RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32), SpecSHA256: strings.Repeat("c", 64), MetaSHA256: strings.Repeat("d", 64),
	}}
	receipt, err := observed.Receipt()
	if err != nil {
		t.Fatal(err)
	}
	if receipt.SupervisorRef() != binding {
		t.Fatal("receipt dropped installed executable representation")
	}
	if err = supervisorreceipt.ValidateSupervisorReceipt(receipt); err != nil {
		t.Fatal(err)
	}
}

func TestNewClientRejectsHistoricalCopyAsInstalledSelection(t *testing.T) {
	_, historical := testsupport.LegacyRef(t)
	client, err := NewClient(historical, Options{RuntimeClientExecutable: historical.ClientExecutable})
	if client != nil {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}
	if !errors.Is(err, protocol.ErrBinding) || client != nil {
		t.Fatalf("historical executable copy accepted as installed transport: client=%t err=%v", client != nil, err)
	}
}

func TestNewClientRejectsHistoricalCopyWithFreshMarker(t *testing.T) {
	_, binding := testsupport.LegacyRef(t)
	binding.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	binding.ClientSHA256, binding.DaemonSHA256 = "", ""
	client, err := NewClient(binding, Options{})
	if client != nil {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}
	if !errors.Is(err, protocol.ErrBinding) || client != nil {
		t.Fatalf("fresh marker authorized a historical executable copy: client=%t err=%v", client != nil, err)
	}
}

func TestInstalledBindingReadsMetadataWithoutOpeningExecutable(t *testing.T) {
	base := testsupport.CanonicalTemp(t)
	executable := filepath.Join(base, "pueue")
	supervisorfixture.WriteExecutable(t, executable, "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(executable, 0o111); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(base, "pueue.yml")
	configfixture.WriteShared(t, configPath, base)
	resolution, err := pathcontext.FromEnvironment(os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	client := &Client{runtimeBinding: supervisorref.SupervisorRef{ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1, ClientExecutable: executable, ConfigPath: configPath}, options: Options{Resolution: &resolution}}
	binding, err := client.readBinding()
	if err != nil {
		t.Fatalf("metadata-only executable binding failed: %v", err)
	}
	if binding.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 || binding.ClientSHA256 != "" || binding.DaemonSHA256 != "" || binding.ClientExecutable != executable {
		t.Fatalf("fresh binding has program fingerprint: %+v", binding)
	}
	if binding.ConfigDigest == "" || binding.ResolvedConfigSHA256 == "" || binding.Endpoint == "" {
		t.Fatalf("config identity was lost: %+v", binding)
	}
	if err = os.Chmod(executable, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = client.readBinding(); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("non-executable role accepted: %v", err)
	}
}
