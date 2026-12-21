package launchcheck_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/outcome"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/launchfiles"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func configureLaunchFiles(meta *taskmeta.MetaRecord, plan *execution.Plan) {
	plan.Arguments = append(plan.Arguments, "", "")
	plan.InputFiles = []launchfiles.InputFile{{Name: "settings.json", ArgumentIndex: 1, Content: `{"safe":true}`}}
	plan.OutputArtifacts = []launchfiles.OutputArtifact{{Name: "answer.txt", ArgumentIndex: 2}}
	plan.OutputWriterContract = launchfiles.OutputWriterProcessExitEOF
	meta.InputFiles = plan.InputFiles
	meta.OutputArtifacts = plan.OutputArtifacts
	meta.OutputWriterContract = plan.OutputWriterContract
}

func TestLaunchFilesBindBeforeStartAndImportAfterCapture(t *testing.T) {
	td, permit, plan, _ := runfixture.WithPlan(t, "echo", configureLaunchFiles)
	captureEntered := make(chan struct{})
	captureRelease := make(chan struct{})
	var once sync.Once
	startFailure := errors.New("injected start failure")
	opts := execution.Options{Hooks: execution.Hooks{
		Start: func(cmd *exec.Cmd) error {
			input, err := os.ReadFile(cmd.Args[2])
			if err != nil || !bytes.Equal(input, []byte(plan.InputFiles[0].Content)) {
				return errors.New("input was not materialized before start")
			}
			if err := os.WriteFile(cmd.Args[3], []byte("captured artifact"), 0o600); err != nil {
				return err
			}
			return startFailure
		},
		Capture: func(_ string, dst io.Writer, src io.Reader) error {
			once.Do(func() { close(captureEntered) })
			<-captureRelease
			_, err := io.Copy(dst, src)
			return err
		},
	}}
	completed := make(chan outcome.Result, 1)
	go func() { completed <- execution.Run(td, permit, plan, opts) }()
	select {
	case <-captureEntered:
	case early := <-completed:
		t.Fatalf("execution ended before capture: %+v", early)
	}
	for _, path := range []string{"provider.exit", "raw/answer.txt"} {
		if _, err := os.Stat(filepath.Join(td.Dir, path)); !errors.Is(err, os.ErrNotExist) {
			close(captureRelease)
			<-completed
			t.Fatalf("%s existed before capture EOF: %v", path, err)
		}
	}
	close(captureRelease)
	result := <-completed
	runfixture.Require(t, errors.Join(result.Error, result.CleanupError, result.StopError))
	if result.Outcome == nil || result.Outcome.Verdict != task.VerdictRejected {
		t.Fatalf("start failure was not rejected: %+v", result)
	}
	content, err := os.ReadFile(filepath.Join(td.Dir, "raw", "answer.txt"))
	runfixture.Require(t, err)
	if string(content) != "captured artifact" {
		t.Fatalf("wrong imported bytes: %q", content)
	}
	if plan.Arguments[1] != "" || plan.Arguments[2] != "" {
		t.Fatal("execution mutated the provider's argv declaration")
	}
}

func TestLaunchFilesRejectChangedDeclarationWithoutConsumingPermit(t *testing.T) {
	td, permit, plan, _ := runfixture.WithPlan(t, "echo", configureLaunchFiles)
	plan.InputFiles = []launchfiles.InputFile{{Name: "settings.json", ArgumentIndex: 1, Content: "changed"}}
	result := execution.Run(td, permit, plan, execution.Options{})
	if !errors.Is(result.Error, taskfault.ErrIdentityMismatch) || permit.IsConsumed() {
		t.Fatalf("changed content gained launch authority: %+v", result)
	}
}

func TestLaunchFilesStartFailureWithAbsentOutputStillSeals(t *testing.T) {
	td, permit, plan, _ := runfixture.WithPlan(t, "echo", configureLaunchFiles)
	result := execution.Run(td, permit, plan, execution.Options{Hooks: execution.Hooks{Start: func(*exec.Cmd) error {
		return errors.New("no child started")
	}}})
	runfixture.Require(t, errors.Join(result.Error, result.CleanupError, result.StopError))
	if result.Outcome == nil || result.Outcome.Verdict != task.VerdictRejected {
		t.Fatalf("missing rejected outcome: %+v", result)
	}
	seal, err := os.ReadFile(filepath.Join(td.Dir, "provider.exit"))
	runfixture.Require(t, err)
	if strings.Contains(string(seal), "raw/answer.txt") {
		t.Fatal("absent output fabricated a manifest entry")
	}
}
