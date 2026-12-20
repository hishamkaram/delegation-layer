package repairfixture

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gatewayoptions "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/commandfixture"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/sdkfixture"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	taskrootbinding "github.com/hishamkaram/delegation-layer/internal/task/rootbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Runtime struct {
	sdkfixture.Client
	Inactive bool
}

func (c *Runtime) RuntimeInactive(context.Context, string) (bool, error) {
	return c.Inactive, nil
}

func WriteHistoricalIntent(t *testing.T, store *taskdir.Store, intent infrastartup.StartupIntent) {
	t.Helper()
	journal, err := store.OpenInfrastructureContext(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	created, putErr := journal.PutContext(t.Context(), "intent-00000000000000000001.json", intent)
	if err := errors.Join(putErr, journal.Close()); err != nil || !created {
		t.Fatalf("creating historical intent: created=%v err=%v", created, err)
	}
}

func New(t *testing.T) (string, *Runtime, gatewayoptions.Dependencies) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	store, err := taskdir.InitializeConnectorStoreContext(t.Context(), root, predicate.Default(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	root = pin.Root()
	origin := taskrootbinding.RootContextCoordinates{Device: pin.Device() + 1, Inode: pin.Inode()}
	token, err := taskrootbinding.ConnectorRootToken(pin.RootID(), origin)
	if err != nil {
		t.Fatal(err)
	}
	inputs := infrastartup.StartupInputs{
		Kind: infrastartup.StartupRootOwner, Root: root, RootID: pin.RootID(), RootDevice: origin.Device, RootInode: origin.Inode,
		BootID:    "linux:11111111-2222-3333-4444-555555555555",
		Artifacts: infrastartup.Artifacts{Runner: filepath.Join(filepath.Dir(root), "installed-runner")},
		Context:   infralaunch.LaunchContextReference{SHA256: strings.Repeat("d", 64)},
	}
	digest, err := inputs.Digest()
	if err != nil {
		t.Fatal(err)
	}
	intent := infrastartup.StartupIntent{Protocol: infraprotocol.RecordProtocolVersion, Sequence: 1, Epoch: strings.Repeat("e", 32), Inputs: inputs, InputsSHA256: digest, AcceptedAt: "2026-11-03T00:00:00Z", Deadline: "2026-11-03T00:00:30Z"}
	if err = intent.Validate(); err != nil {
		t.Fatal(err)
	}
	WriteHistoricalIntent(t, store, intent)
	profile := filepath.Join(root, "gateway")
	if err = os.Mkdir(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(profile, "profile.json"), []byte("retained-profile-and-credential\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	client := &Runtime{Inactive: true, Client: sdkfixture.Client{Local: deviceclient.LocalContextInfo{DelegateRoot: root, DelegateRootContext: token}}}
	return root, client, commandfixture.Dependencies(t, client)
}

func Store(t *testing.T, root string, deps gatewayoptions.Dependencies) *taskdir.Store {
	t.Helper()
	store, err := taskdir.OpenExistingStoreMetadataContext(t.Context(), root, deps.Predicates)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return store
}
