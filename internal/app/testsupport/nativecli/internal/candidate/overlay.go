package candidate

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	clienv "github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/environment"
	isolatedcmd "github.com/hishamkaram/delegation-layer/internal/execution/isolated"
)

func BuildOrphanRunner(t *testing.T, ctx context.Context, sourceRoot, base, bin string) {
	t.Helper()
	// These maintained Go fixtures compile inside the real managed packages.
	appSource := filepath.Join(sourceRoot, "internal/app/testdata/runtime_restart_orphan/host.go")
	entrySource := filepath.Join(sourceRoot, "cmd/delegate-run/testdata/runtime_restart_orphan/entry.go")
	overlay := struct{ Replace map[string]string }{Replace: map[string]string{
		filepath.Join(sourceRoot, "internal/app/runtime_restart_fault_fixture.go"):     appSource,
		filepath.Join(sourceRoot, "cmd/delegate-run/runtime_restart_fault_fixture.go"): entrySource,
	}}
	data, err := json.Marshal(overlay)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "orphan-overlay.json")
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	compiler, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	owner, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(compiler, "build", "-overlay", path, "-buildvcs=false", "-ldflags", "-X main.version=dev", "-o", filepath.Join(bin, "delegate-run"), "./cmd/delegate-run")
	command.Dir = sourceRoot
	command.Env = clienv.Merge(os.Environ(), map[string]string{"GOTOOLCHAIN": "local", "CGO_ENABLED": "0", "GOPROXY": "off", "GOSUMDB": "off"})
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	if err = isolatedcmd.Run(ctx, owner, command); err != nil {
		t.Fatalf("owned abrupt-exit runner build: %v: %.4096s", err, output.String())
	}
}
