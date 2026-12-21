package workspace_test

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/commandfixture"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/sdkfixture"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/rootcontext"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/testcontext"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
)

func TestGatewayWorkspaceAliasUpdatePreservesSDKRevision(t *testing.T) {
	id := strings.Repeat("a", 32)
	client := &sdkfixture.Client{}
	a := input.Arguments{Action: "workspace", WorkspaceAction: "update"}
	fs := flag.NewFlagSet("workspace", flag.ContinueOnError)
	input.RegisterFlags(fs, &a)
	if err := fs.Parse([]string{"--expected-revision", "7", "--alias", "renamed"}); err != nil {
		t.Fatal(err)
	}
	if err := a.Validate([]string{id}); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "unused-state")
	canonical, err := config.CanonicalizePath(root)
	if err != nil {
		t.Fatal(err)
	}
	client.Local.DelegateRoot = canonical
	if code := gatewaycommand.Run(testcontext.Bounded(t), a, root, true, io.Discard, io.Discard, commandfixture.Dependencies(t, client)); code != 0 {
		t.Fatalf("update exit%d", code)
	}
	if client.UpdateRevision != 7 || client.Update.Alias != "renamed" {
		t.Fatalf("lost exact alias or revision: %+v", client.Update)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("local SDK alias update initialized Native state: %v", err)
	}
}

func TestGatewayAllowInspectsExplicitExistingDirectoryAndHidesTokens(t *testing.T) {
	ctx := testcontext.Bounded(t)
	root, observation, err := rootcontext.Inspect(ctx, filepath.Join(t.TempDir(), "state"), predicate.Default(), true)
	if err != nil {
		t.Fatal(err)
	}
	client := &sdkfixture.Client{Local: deviceclient.LocalContextInfo{DelegateRoot: root, DelegateRootContext: observation.RootToken}}
	a := input.Arguments{Action: "workspace", WorkspaceAction: "allow", Directory: t.TempDir(), Alias: "approved"}
	var output, diagnostic bytes.Buffer
	if code := gatewaycommand.Run(ctx, a, root, true, &output, &diagnostic, commandfixture.Dependencies(t, client)); code != 0 {
		t.Fatalf("allow exit=%d output=%s", code, output.String())
	}
	if client.AllowCalls != 1 || client.Approval.NativeContext == "" || client.Approval.Alias != "approved" {
		t.Fatal("workspace approval lost inspected context or copied a second policy authority")
	}
	if bytes.Contains(output.Bytes(), []byte(client.Approval.NativeContext)) || bytes.Contains(output.Bytes(), []byte(observation.RootToken)) {
		t.Fatal("local identity token leaked")
	}
	missing := filepath.Join(t.TempDir(), "absent")
	a.Directory = missing
	if code := gatewaycommand.Run(ctx, a, root, true, io.Discard, io.Discard, commandfixture.Dependencies(t, client)); code == 0 || client.AllowCalls != 1 {
		t.Fatal("missing workspace was approved")
	}
	if _, err = os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("workspace was created: %v", err)
	}
}

// A conflict or identity mismatch joined to a failed durability proof is not
// established, so the public failure names neither: the witness behind it was
// never proven and a retry repeats the proof.
