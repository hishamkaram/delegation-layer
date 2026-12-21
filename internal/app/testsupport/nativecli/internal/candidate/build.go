package candidate

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/environment"
	isolatedcmd "github.com/hishamkaram/delegation-layer/internal/execution/isolated"
)

func BuildPair(t *testing.T, parent context.Context, sourceRoot, bin string) {
	t.Helper()
	owner, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	compiler, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	requireBuildCompilerWithin(t, parent, owner, compiler, sourceRoot)
	// Equivalent to the existing candidate-pair builder: only build source
	// into this owned installation. The canonical isolated owner joins the Go
	// compiler's entire tree; no installed executable is copied or hashed.
	for _, name := range []string{"delegate", "delegate-run"} {
		ctx, cancel := context.WithTimeout(parent, 15*time.Minute)
		command := exec.Command(compiler, "build", "-buildvcs=false", "-ldflags", "-X main.version=dev", "-o", filepath.Join(bin, name), "./cmd/"+name)
		command.Dir = sourceRoot
		command.Env = environment.Merge(os.Environ(), map[string]string{"GOTOOLCHAIN": "local", "CGO_ENABLED": "0", "GOPROXY": "off", "GOSUMDB": "off"})
		var stdout, stderr bytes.Buffer
		command.Stdout, command.Stderr = &stdout, &stderr
		buildErr := isolatedcmd.Run(ctx, owner, command)
		cancel()
		if buildErr != nil {
			t.Fatalf("owned %s build failed after canonical compiler-tree cleanup: %v: %.4096s", name, buildErr, stdout.String()+stderr.String())
		}
	}
}

func requireBuildCompilerWithin(t *testing.T, parent context.Context, owner, compiler, sourceRoot string) {
	t.Helper()
	pin, err := os.ReadFile(filepath.Join(sourceRoot, ".go-version"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Minute)
	defer cancel()
	command := exec.Command(compiler, "version")
	command.Dir = sourceRoot
	command.Env = environment.Merge(os.Environ(), map[string]string{"GOTOOLCHAIN": "local", "GOPROXY": "off", "GOSUMDB": "off"})
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if err = isolatedcmd.Run(ctx, owner, command); err != nil {
		t.Fatalf("pinned compiler observation failed: %v", err)
	}
	fields := strings.Fields(stdout.String())
	if len(fields) != 4 || fields[0] != "go" || fields[1] != "version" || fields[2] != "go"+strings.TrimSpace(string(pin)) || fields[3] != runtime.GOOS+"/"+runtime.GOARCH {
		t.Fatal("candidate builder requires the repository's pinned native Go compiler on PATH")
	}
}
