package gatewaycommand

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/commandfixture"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/sdkfixture"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/testcontext"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
)

func TestGatewayExplicitRootCannotOverrideSavedProfileSource(t *testing.T) {
	client := &sdkfixture.Client{Local: deviceclient.LocalContextInfo{DelegateRoot: filepath.Join(t.TempDir(), "original-state")}}
	a := input.Arguments{Action: "workspace", WorkspaceAction: "list", Profile: filepath.Join(t.TempDir(), "profile")}
	var output, diagnostic bytes.Buffer
	code := Run(testcontext.Bounded(t), a, filepath.Join(t.TempDir(), "other-state"), true, &output, &diagnostic, commandfixture.Dependencies(t, client))
	if code == 0 || !strings.Contains(output.String(), "gateway_source_conflict") {
		t.Fatalf("explicit root ignored: exit%d output%s", code, output.String())
	}
}
