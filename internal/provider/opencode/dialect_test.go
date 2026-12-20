package opencode

import (
	"errors"
	"strings"
	"testing"

	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	oclaunch "github.com/hishamkaram/delegation-layer/internal/provider/opencode/launch"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/nativemode"
	ocfixture "github.com/hishamkaram/delegation-layer/internal/provider/opencode/testsupport"
)

func TestCandidateInspectionRefusesUnknownDialect(t *testing.T) {
	cli := providercli.CLIInfo{Path: "/usr/bin/opencode", SHA256: strings.Repeat("a", 64)}
	request := ocfixture.ProfileRequest(oclaunch.ModeWorkspaceWrite)
	if _, err := candidateInspection(cli, request, nil, oclaunch.NativeV2); err != nil {
		t.Fatalf("known dialect rejected by the same inputs: %v", err)
	}
	for _, dialect := range []oclaunch.Dialect{0, oclaunch.Pure + 1} {
		if _, err := candidateInspection(cli, request, nil, dialect); !errors.Is(err, nativemode.ErrUnsupportedProfile) {
			t.Fatalf("dialect %d error=%v want nativemode.ErrUnsupportedProfile", dialect, err)
		}
	}
}
