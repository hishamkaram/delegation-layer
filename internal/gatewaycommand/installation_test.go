package gatewaycommand

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/historysnapshot"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/savedprofile"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/enrollment"

	gatewayoptions "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/commandfixture"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/rootcontext"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/testcontext"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
)

type upgradeFixture struct {
	root          string
	profile       string
	rootToken     string
	oldExecutable string
	newExecutable string
	enrollment    *enrollment.Fixture
	dependencies  gatewayoptions.Dependencies
	client        *upgradeClient
	native        *upgradeNative
	services      *upgradeServices
	gui           *guiSDKRunner
	history       map[string][]byte
	identity      map[string][]byte
}

func newUpgradeFixture(t *testing.T) *upgradeFixture {
	t.Helper()
	root, observed, err := rootcontext.Inspect(testcontext.Bounded(t), filepath.Join(t.TempDir(), "state"), predicate.Default(), true)
	if err != nil {
		t.Fatal(err)
	}
	f := &upgradeFixture{root: root, profile: filepath.Join(root, "gateway"), rootToken: observed.RootToken, enrollment: enrollment.New(t)}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.oldExecutable, f.newExecutable = filepath.Join(base, "old-keg", "delegate"), filepath.Join(base, "new-keg", "delegate")
	for _, path := range []string{f.oldExecutable, f.newExecutable} {
		if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, []byte("#!/bin/sh\nexit 64\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	caPath := filepath.Join(base, "server-ca.pem")
	if err = os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.enrollment.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	token := struct {
		Token  string    `json:"token"`
		Device string    `json:"device_id"`
		Expiry time.Time `json:"expires_at"`
	}{base64.RawURLEncoding.EncodeToString(make([]byte, 32)), "upgrade-device", time.Now().Add(time.Hour)}
	tokenBytes, err := json.Marshal(token)
	if err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	options := deviceclient.ConnectOptions{GatewayURL: f.enrollment.URL(), ProfileDirectory: f.profile, DelegateExecutable: f.oldExecutable, DelegateRoot: f.root, DelegateRootContext: f.rootToken, DeviceName: "upgrade-fixture", PrivateCAFile: caPath, EnrollmentTokenReader: bytes.NewReader(tokenBytes), Workspaces: []deviceclient.WorkspaceApproval{{Alias: "approved", Directory: workspace, NativeContext: "fixture-workspace-token"}}}
	if _, err = deviceclient.Connect(testcontext.Bounded(t), options); err != nil {
		t.Fatal(err)
	}
	workspaces, err := deviceclient.ListWorkspaces(t.Context(), f.profile)
	if err != nil || len(workspaces) != 1 {
		t.Fatalf("workspace setup failed: %v", err)
	}
	if _, err = deviceclient.RemoveWorkspace(t.Context(), f.profile, workspaces[0].ID, workspaces[0].Revision); err != nil {
		t.Fatal(err)
	}
	savedprofile.Downgrade(t, f.profile)
	f.history = historysnapshot.Tasks(t, f.root)
	f.identity = historysnapshot.Tree(t, filepath.Join(f.profile, "identity"))
	f.client, f.native, f.services = &upgradeClient{}, &upgradeNative{root: f.root, rootToken: f.rootToken}, &upgradeServices{}
	f.dependencies = commandfixture.Dependencies(t, f.client)
	f.dependencies.Executable, f.dependencies.Services, f.dependencies.NativeInstallation = f.newExecutable, f.services, f.native
	guiSDKControl(t, f)
	return f
}

func (f *upgradeFixture) assertPreserved(t *testing.T) {
	t.Helper()
	for path, want := range f.identity {
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("upgrade changed credential evidence %s: %v", filepath.Base(path), err)
		}
	}
	for path, want := range f.history {
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("upgrade changed task history %s: %v", filepath.Base(path), err)
		}
	}
	if f.enrollment.Requests() != 1 {
		t.Fatal("upgrade re-enrolled the device")
	}
}

func (f *upgradeFixture) run(t *testing.T, preview bool) (gatewayreply.Response, int) {
	t.Helper()
	var output, diagnostic bytes.Buffer
	code := Run(testcontext.Bounded(t), input.Arguments{Action: "upgrade", Profile: f.profile, Preview: preview, AcceptExecutionPolicyRemoval: !preview}, f.root, true, &output, &diagnostic, f.dependencies)
	var response gatewayreply.Response
	if err := json.Unmarshal(output.Bytes(), &response); err != nil {
		t.Fatalf("upgrade exit%d could not decode response: %v", code, err)
	}
	if bytes.Contains(output.Bytes(), []byte(f.rootToken)) || bytes.Contains(output.Bytes(), []byte("private-legacy-policy-canary")) {
		t.Fatal("upgrade response exposed private source or policy contents")
	}
	return response, code
}

var errUpgradeFixture = errors.New("upgrade fixture interruption")
