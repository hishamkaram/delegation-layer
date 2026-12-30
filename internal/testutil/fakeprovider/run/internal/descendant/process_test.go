package descendant_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/internal/testsupport/configfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/run/internal/descendant/internal/processfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/run/internal/invocation"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestCompiledParentExitTracksChildUntilNaturalClose(t *testing.T) {
	p := processfixture.New(t)
	dir := p.Dir()
	binary, workdir := buildCompiledProvider(t, dir)
	cfg := configfixture.New(dir, "parent_exit")
	cfg.ChildLifetimeMS = 10_000
	cfg.RendezvousPath = p.Rendezvous()
	marker := filepath.Join(dir, "shell-must-not-run")
	cfg.Argv = []string{"$(literal)", "value;token", "$(touch '" + strings.ReplaceAll(marker, "'", "'\\''") + "')"}
	configPath := configfixture.Write(t, dir, cfg)
	p.Start(t, binary, workdir, configPath, cfg.Argv)
	pid, err := p.Observe(hanglimit.Duration)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if err = p.AwaitParent(ctx); err != nil {
		t.Fatalf("provider parent: %v", err)
	}
	answerBeforeRelease := p.AnswerBeforeRelease(20 * time.Millisecond)
	if err = p.Release(); err != nil {
		t.Fatal(err)
	}
	outputCtx, stop := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer stop()
	output, err := p.Output(outputCtx)
	if err != nil {
		t.Fatal(err)
	}
	assertCompiledChildOutput(t, output, answerBeforeRelease)
	assertLiteralArgvWasInert(t, dir, cfg.Argv)
	parent, child := readParentChildReceipts(t, filepath.Join(dir, "invocations"))
	if child.PID != pid {
		t.Fatalf("waiting child PID %d, completed child PID %d", pid, child.PID)
	}
	assertParentChildReceipts(t, parent, child, cfg.Argv)
}

func TestInterruptedObservationKeepsWaitAndBothDrains(t *testing.T) {
	var p *processfixture.Process
	if !t.Run("observer leaves while the child holds both streams", func(t *testing.T) {
		p = processfixture.New(t)
		binary, workdir := buildCompiledProvider(t, p.Dir())
		cfg := configfixture.New(p.Dir(), "parent_exit")
		cfg.ChildLifetimeMS = 10_000
		cfg.RendezvousPath = p.Rendezvous()
		p.Start(t, binary, workdir, configfixture.Write(t, p.Dir(), cfg), cfg.Argv)
		if _, err := p.Observe(hanglimit.Duration); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := p.Output(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("stream observation did not expire during the hold: %v", err)
		}
		// No explicit Wait or release: subtest cleanup owns both.
	}) {
		return
	}
	if _, err := os.Stat(p.Dir()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fixture survived completed cleanup: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if err := p.AwaitParent(ctx); err != nil {
		t.Fatal(err)
	}
	output, err := p.Output(ctx)
	if err != nil {
		t.Fatal(err)
	}
	assertCompiledChildOutput(t, output, false)
}

func assertCompiledChildOutput(t *testing.T, output []byte, answerBeforeRelease bool) {
	t.Helper()
	if !bytes.Contains(output, []byte(`"type":"session"`)) || !bytes.Contains(output, []byte(`"type":"answer_chunk"`)) || !bytes.Contains(output, []byte(`"type":"result"`)) {
		t.Fatalf("compiled child output=%q", output)
	}
	if answerBeforeRelease {
		t.Fatalf("child answer arrived before rendezvous release: %q", output)
	}
}

func assertLiteralArgvWasInert(t *testing.T, dir string, argv []string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(dir, "shell-must-not-run")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("shell-looking argv %q was executed: %v", argv, err)
	}
}

func assertParentChildReceipts(t *testing.T, parent, child invocation.Receipt, argv []string) {
	t.Helper()
	if parent.ChildPID <= 0 || child.PID != parent.ChildPID || !parent.Natural || !child.Natural {
		t.Fatalf("parent=%+v child=%+v", parent, child)
	}
	parentCompleted, err := time.Parse(time.RFC3339Nano, parent.Completed)
	if err != nil {
		t.Fatal(err)
	}
	childCompleted, err := time.Parse(time.RFC3339Nano, child.Completed)
	if err != nil {
		t.Fatal(err)
	}
	if !parentCompleted.Before(childCompleted) {
		t.Fatalf("parent completion %s did not precede child completion %s", parent.Completed, child.Completed)
	}
	if len(parent.Argv) != len(argv) || !slices.Equal(parent.Argv, argv) {
		t.Fatalf("parent literal argv=%q want=%q", parent.Argv, argv)
	}
}

func buildCompiledProvider(t *testing.T, dir string) (string, string) {
	t.Helper()
	binary := filepath.Join(dir, "provider")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", binary, "./cmd/provider")
	packageDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// Build and run from the fakeprovider package, as the wrapper does.
	build.Dir = filepath.Join(packageDir, "..", "..", "..")
	buildOutput, err := build.CombinedOutput()
	if err != nil {
		t.Fatalf("building compiled provider: %v\n%s", err, buildOutput)
	}
	return binary, build.Dir
}

func readParentChildReceipts(t *testing.T, invocations string) (invocation.Receipt, invocation.Receipt) {
	t.Helper()
	entries, err := os.ReadDir(invocations)
	if err != nil {
		t.Fatal(err)
	}
	var parent, child invocation.Receipt
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(invocations, entry.Name(), "provider.complete.json"))
		if readErr != nil {
			t.Fatal(readErr)
		}
		var receipt invocation.Receipt
		if err = json.Unmarshal(data, &receipt); err != nil {
			t.Fatal(err)
		}
		switch receipt.Scenario {
		case "parent_exit":
			parent = receipt
		case "child":
			child = receipt
		}
	}
	if parent.InvocationID == "" || child.InvocationID == "" {
		t.Fatalf("missing parent/child completion receipts in %s", invocations)
	}
	return parent, child
}
